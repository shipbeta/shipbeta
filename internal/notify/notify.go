// Package notify sends ShipBeta's emails from the job queue, so a slow or
// broken mail server never holds up anything else.
package notify

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/mail"
	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/store"
)

// Queue keeps emails apart from build processing.
const Queue = "email"

type Service struct {
	Store     *store.Store
	Mail      mail.Config
	PublicURL string
	Access    *access.Signers
	Log       *slog.Logger

	jobs *river.Client[pgx.Tx]
}

func (s *Service) Enabled() bool { return s != nil && s.Mail.Enabled() }

// Links that sign someone in are made when the email is sent, so the queue never
// contains a secret.
type announceArgs struct {
	OrgID   uuid.UUID  `json:"orgId"`
	BuildID uuid.UUID  `json:"buildId"`
	LinkID  *uuid.UUID `json:"linkId,omitempty"`
}
type buildEmailArgs struct {
	OrgID    uuid.UUID `json:"orgId"`
	BuildID  uuid.UUID `json:"buildId"`
	LinkID   uuid.UUID `json:"linkId"`
	TesterID uuid.UUID `json:"testerId"`
}

// These two hold the address someone typed. Whether it belongs to anyone is only
// looked up in the job, so the time a request takes doesn't reveal it.
type signInArgs struct {
	OrgID  uuid.UUID `json:"orgId"`
	LinkID uuid.UUID `json:"linkId"`
	Email  string    `json:"email"`
}
type resetArgs struct {
	Email string `json:"email"`
}

func (announceArgs) Kind() string   { return "announce_build" }
func (buildEmailArgs) Kind() string { return "email_build" }
func (signInArgs) Kind() string     { return "email_sign_in" }
func (resetArgs) Kind() string      { return "email_password_reset" }

func opts(attempts int) river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: attempts}
}
func (announceArgs) InsertOpts() river.InsertOpts   { return opts(5) }
func (buildEmailArgs) InsertOpts() river.InsertOpts { return opts(8) } // for about an hour
func (signInArgs) InsertOpts() river.InsertOpts     { return opts(4) }
func (resetArgs) InsertOpts() river.InsertOpts      { return opts(4) }

func (s *Service) Register(w *river.Workers) {
	river.AddWorker(w, river.WorkFunc(s.workAnnounce))
	river.AddWorker(w, river.WorkFunc(s.workBuildEmail))
	river.AddWorker(w, river.WorkFunc(s.workSignIn))
	river.AddWorker(w, river.WorkFunc(s.workReset))
}

func (s *Service) Use(client *river.Client[pgx.Tx]) { s.jobs = client }

// Announce tells testers about a build: everyone whose link follows the newest
// build, or only the group of one new link.
func (s *Service) Announce(ctx context.Context, tx pgx.Tx, org, build uuid.UUID, link *uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	_, err := s.jobs.InsertTx(ctx, tx, announceArgs{org, build, link}, nil)
	return err
}

func (s *Service) SignIn(ctx context.Context, link store.ShareLink, email string) error {
	_, err := s.jobs.Insert(ctx, signInArgs{link.OrgID, link.ID, email}, nil)
	return err
}

func (s *Service) PasswordReset(ctx context.Context, email string) error {
	_, err := s.jobs.Insert(ctx, resetArgs{email}, nil)
	return err
}

// announced returns the build that the emailed link opens, which for links that
// follow the newest build isn't always the one the job was made for.
func (s *Service) announced(ctx context.Context, a announceArgs) (store.Build, error) {
	b, err := s.Store.GetBuild(ctx, store.GetBuildParams{OrgID: a.OrgID, ID: a.BuildID})
	if err != nil {
		return b, err
	}
	if a.LinkID != nil {
		l, err := s.Store.GetLink(ctx, store.GetLinkParams{OrgID: a.OrgID, ID: *a.LinkID})
		if err != nil || l.BuildID != nil {
			return b, err
		}
	}
	return s.Store.LatestReadyBuild(ctx, store.LatestReadyBuildParams{OrgID: a.OrgID, AppID: b.AppID})
}

func (s *Service) workAnnounce(ctx context.Context, job *river.Job[announceArgs]) error {
	a := job.Args
	b, err := s.announced(ctx, a)
	if store.IsNotFound(err) {
		return nil // deleted in the meantime
	} else if err != nil {
		return err
	}
	if b.Status != "ready" || a.LinkID == nil && b.ID != a.BuildID {
		return nil // an older upload that finished after a newer one isn't news
	}
	if parser.InstallProblem(b.Signing, b.ProfileExpiresAt, time.Now()) != "" {
		return nil // nobody could install it
	}
	targets, err := s.Store.BuildEmailTargets(ctx, store.BuildEmailTargetsParams{OrgID: a.OrgID, AppID: *b.AppID, LinkID: a.LinkID})
	if err != nil || len(targets) == 0 {
		return err
	}
	// All or none, together with this job's completion, so a retry can't send twice.
	return s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) error {
		var jobs []river.InsertManyParams
		for _, t := range targets {
			// An upload and a new link can both announce the same build.
			n, err := q.LogBuildEmail(ctx, store.LogBuildEmailParams{OrgID: a.OrgID, LinkID: t.LinkID, BuildID: b.ID, TesterID: t.TesterID})
			if err != nil {
				return err
			}
			if n > 0 {
				jobs = append(jobs, river.InsertManyParams{Args: buildEmailArgs{a.OrgID, b.ID, t.LinkID, t.TesterID}})
			}
		}
		if len(jobs) > 0 {
			if _, err := s.jobs.InsertManyTx(ctx, tx, jobs); err != nil {
				return err
			}
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

// recipient loads a link and a tester who may still use it.
func (s *Service) recipient(ctx context.Context, org, link, tester uuid.UUID) (l store.ShareLink, t store.Tester, ok bool, err error) {
	l, err = s.Store.GetLink(ctx, store.GetLinkParams{OrgID: org, ID: link})
	if err == nil && l.GroupID != nil && l.RevokedAt == nil && (l.ExpiresAt == nil || l.ExpiresAt.After(time.Now())) {
		t, err = s.Store.GroupTester(ctx, store.GroupTesterParams{OrgID: org, GroupID: *l.GroupID, ID: tester})
		ok = err == nil
	}
	if store.IsNotFound(err) {
		err = nil
	}
	return l, t, ok, err
}

func (s *Service) linkFor(l store.ShareLink, tester uuid.UUID, ttl time.Duration) (string, error) {
	token, err := s.Access.TesterLogin.Sign(access.Tester{ID: tester, Link: l.ID}, ttl)
	return s.PublicURL + "/i/" + l.Slug + "#t=" + token, err // after "#", so it stays out of server logs
}

func (s *Service) workBuildEmail(ctx context.Context, job *river.Job[buildEmailArgs]) error {
	err := s.sendBuildEmail(ctx, job.Args)
	if err != nil && job.Attempt >= job.MaxAttempts {
		// Forget it, so turning the emails off and on again sends it once the mail
		// server works.
		a := job.Args
		if ferr := s.Store.ForgetBuildEmail(ctx, store.ForgetBuildEmailParams{LinkID: a.LinkID, BuildID: a.BuildID, TesterID: a.TesterID, OrgID: a.OrgID}); ferr != nil {
			return errors.Join(err, ferr)
		}
	}
	return err
}

func (s *Service) sendBuildEmail(ctx context.Context, a buildEmailArgs) error {
	l, t, ok, err := s.recipient(ctx, a.OrgID, a.LinkID, a.TesterID)
	if err != nil || !ok {
		return err
	}
	if out, err := s.Store.HasOptedOut(ctx, store.HasOptedOutParams{OrgID: a.OrgID, Email: t.Email}); err != nil || out {
		return err
	}
	b, err := s.Store.GetBuild(ctx, store.GetBuildParams{OrgID: a.OrgID, ID: a.BuildID})
	if store.IsNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	org, err := s.Store.GetOrganization(ctx, a.OrgID)
	if err != nil {
		return err
	}
	url, err := s.linkFor(l, t.ID, access.BuildEmailTTL)
	if err != nil {
		return err
	}
	token, err := s.Access.UnsubscribeToken(a.OrgID, t.Email)
	if err != nil {
		return err
	}
	version := b.Version
	if b.BuildNumber != "" && b.BuildNumber != b.Version {
		version += " (" + b.BuildNumber + ")"
	}
	e := email{
		Subject: b.Name + " " + version + " is ready to test",
		Title:   b.Name + " " + version,
		Intro:   org.Name + " shared a new build with you.",
		Notes:   b.Notes, Button: "Open the install page", URL: url,
		Outro:       "Open this email on the phone you test with. The link is personal, so please don't forward it.",
		Unsubscribe: s.PublicURL + "/unsubscribe/" + token,
	}
	return s.send(ctx, t.Email, e)
}

func (s *Service) workSignIn(ctx context.Context, job *river.Job[signInArgs]) error {
	a := job.Args
	l, err := s.Store.GetLink(ctx, store.GetLinkParams{OrgID: a.OrgID, ID: a.LinkID})
	if store.IsNotFound(err) || err == nil && l.GroupID == nil {
		return nil
	} else if err != nil {
		return err
	}
	who, err := s.Store.GroupTesterByEmail(ctx, store.GroupTesterByEmailParams{OrgID: a.OrgID, GroupID: *l.GroupID, Email: a.Email})
	if store.IsNotFound(err) {
		return nil // not on the list
	} else if err != nil {
		return err
	}
	l, t, ok, err := s.recipient(ctx, a.OrgID, a.LinkID, who.ID)
	if err != nil || !ok {
		return err
	}
	if time.Since(job.CreatedAt) > access.SignInTTL {
		return nil // they have given up waiting
	}
	url, err := s.linkFor(l, t.ID, access.SignInTTL)
	if err != nil {
		return err
	}
	org, err := s.Store.GetOrganization(ctx, a.OrgID)
	if err != nil {
		return err
	}
	return s.send(ctx, t.Email, email{
		Subject: "Your sign-in link for " + org.Name, Title: "Open your test app",
		Intro:  "Use this link to open the install page from " + org.Name + ". It works for 30 minutes.",
		Button: "Open the install page", URL: url,
		Outro: "If you didn't ask for this, you can ignore it.",
	})
}

func (s *Service) workReset(ctx context.Context, job *river.Job[resetArgs]) error {
	u, err := s.Store.UserByEmail(ctx, job.Args.Email)
	if store.IsNotFound(err) || err == nil && time.Since(job.CreatedAt) > access.ResetTTL {
		return nil
	} else if err != nil {
		return err
	}
	token, err := s.Access.Reset.Sign(access.Reset{User: u.ID, Version: u.ResetVersion}, access.ResetTTL)
	if err != nil {
		return err
	}
	return s.send(ctx, u.Email, email{
		Subject: "Choose a new ShipBeta password", Title: "Choose a new password",
		Intro:  "Someone asked to reset the password of your ShipBeta account. The link works once, for an hour.",
		Button: "Choose a new password", URL: s.PublicURL + "/reset#" + token,
		Outro: "If this wasn't you, you can ignore this email. Your password stays the same.",
	})
}

// Invite is sent right away rather than queued, because its link is a secret
// that isn't stored anywhere.
func (s *Service) Invite(ctx context.Context, to, organization, url string) error {
	return s.deliver(ctx, to, email{
		Subject: "Join " + organization + " on ShipBeta", Title: "Join " + organization,
		Intro:  "You're invited to " + organization + " on ShipBeta, where the team shares its test builds. The link works once, for 7 days.",
		Button: "Accept invite", URL: url,
		Outro: "If you don't know " + organization + ", you can ignore this email.",
	})
}

// Test sends an example, so people can check their settings.
func (s *Service) Test(ctx context.Context, to string) error {
	return s.deliver(ctx, to, email{Subject: "ShipBeta can send email", Title: "It works",
		Intro: "Your ShipBeta server can send email.", Button: "Open ShipBeta", URL: s.PublicURL, Outro: "You asked for this test on the server."})
}

// send gives up when the mail server says an address will never work.
func (s *Service) send(ctx context.Context, to string, e email) error {
	err := s.deliver(ctx, to, e)
	if mail.Permanent(err) {
		s.Log.Warn("an email was refused for good", "err", err)
		return river.JobCancel(err)
	}
	return err
}

type email struct {
	Subject, Title, Intro, Notes, Button, URL, Outro, Unsubscribe string
}

//go:embed email.html
var emailHTML string
var layout = template.Must(template.New("email").Parse(emailHTML))

func (s *Service) deliver(ctx context.Context, to string, e email) error {
	var html bytes.Buffer
	if err := layout.Execute(&html, e); err != nil {
		return err
	}
	text := []string{e.Title, e.Intro}
	if e.Notes != "" {
		text = append(text, "What's new:\n"+e.Notes)
	}
	text = append(text, e.Button+":\n"+e.URL, e.Outro)
	if e.Unsubscribe != "" {
		text = append(text, "Stop these emails:\n"+e.Unsubscribe)
	}
	err := s.Mail.Send(ctx, mail.Message{To: to, Subject: e.Subject, Text: strings.Join(text, "\n\n") + "\n", HTML: html.String(), Unsubscribe: e.Unsubscribe})
	if err != nil {
		return fmt.Errorf("sending email: %w", err)
	}
	return nil
}
