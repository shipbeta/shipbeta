package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/store"
)

type Link struct {
	ID           uuid.UUID  `json:"id"`
	URL          string     `json:"url"`
	Name         string     `json:"name"`
	Status       string     `json:"status" enum:"active,expired,limit_reached,off"`
	AppID        uuid.UUID  `json:"appId"`
	BuildID      *uuid.UUID `json:"buildId,omitempty" doc:"Left out when the link always serves the latest build"`
	HasPassword  bool       `json:"hasPassword"`
	GroupID      *uuid.UUID `json:"groupId,omitempty" doc:"Only testers in this group can open the link"`
	Notify       bool       `json:"notify" doc:"The group gets an email about new builds"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	InstallLimit *int32     `json:"installLimit,omitempty"`
	InstallCount int32      `json:"installCount" doc:"Installs started from this link"`
	CreatedAt    time.Time  `json:"createdAt"`
}

type linkOutput struct{ Body Link }

// canAnnounce refuses to email people about a build that phones won't install.
func canAnnounce(b store.Build) error {
	if p := parser.InstallProblem(b.Signing, b.ProfileExpiresAt, time.Now()); p != "" {
		return huma.Error422UnprocessableEntity("Testers couldn't install this build, so there's nothing to email. " + p)
	}
	return nil
}

var errNotifyNeedsGroup = huma.Error422UnprocessableEntity("Only links for a tester group can send emails.")

func (a *API) toLink(l store.ShareLink) Link {
	status := "active"
	switch {
	case l.RevokedAt != nil:
		status = "off"
	case l.ExpiresAt != nil && !l.ExpiresAt.After(time.Now()):
		status = "expired"
	case l.InstallLimit != nil && l.InstallCount >= *l.InstallLimit:
		status = "limit_reached"
	}
	return Link{ID: l.ID, URL: a.Install.LinkURL(l.Slug), Name: l.Name, Status: status, AppID: l.AppID, BuildID: l.BuildID,
		HasPassword: l.PasswordHash != "", GroupID: l.GroupID, Notify: l.Notify, ExpiresAt: l.ExpiresAt, InstallLimit: l.InstallLimit,
		InstallCount: l.InstallCount, CreatedAt: l.CreatedAt}
}

func (a *API) linkRoutes(h huma.API) {
	register(h, op{"list-links", http.MethodGet, "/apps/{id}/links", "List an app's share links, newest first", auth.Viewer, 0}, a.listLinks)
	register(h, op{"create-link", http.MethodPost, "/links", "Create a share link", auth.Developer, http.StatusCreated}, a.createLink)
	register(h, op{"update-link", http.MethodPut, "/links/{id}", "Change a share link's rules", auth.Developer, 0}, a.updateLink)
	register(h, op{"turn-off-link", http.MethodDelete, "/links/{id}", "Turn off a share link for good", auth.Developer, 0}, a.turnOffLink)
}

func (a *API) listLinks(ctx context.Context, in *idInput) (*struct{ Body []Link }, error) {
	org := callerFrom(ctx).OrgID
	if _, err := a.Store.GetApp(ctx, store.GetAppParams{OrgID: org, ID: in.ID}); err != nil {
		return nil, a.fail("loading app", err)
	}
	rows, err := a.Store.ListLinks(ctx, store.ListLinksParams{OrgID: org, AppID: in.ID})
	if err != nil {
		return nil, a.fail("listing links", err)
	}
	out := &struct{ Body []Link }{[]Link{}}
	for _, l := range rows {
		out.Body = append(out.Body, a.toLink(l))
	}
	return out, nil
}

type LinkRules struct {
	Name         string     `json:"name,omitempty" maxLength:"100" doc:"Only you see this"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty" doc:"Leave out for a link that doesn't expire"`
	InstallLimit *int32     `json:"installLimit,omitempty" minimum:"1" maximum:"1000000" doc:"Leave out for no limit"`
	Notify       bool       `json:"notify,omitempty" doc:"Email the group: now, and for every new build if the link follows the latest one"`
	Password     *string    `json:"password,omitempty" maxLength:"100" doc:"At least 8 characters, or empty to remove the password. When changing a link, leave it out to keep the current one."`
}

// check returns the password hash to store, or nil to keep the current one.
func (r LinkRules) check(ctx context.Context, current *store.ShareLink) (*string, error) {
	keepsExpiry := current != nil && current.ExpiresAt != nil && r.ExpiresAt != nil && current.ExpiresAt.Equal(*r.ExpiresAt)
	if r.ExpiresAt != nil && !keepsExpiry && !r.ExpiresAt.After(time.Now()) {
		return nil, huma.Error422UnprocessableEntity("Choose an expiry date in the future.")
	}
	switch {
	case r.Password == nil && current != nil:
		return nil, nil
	case r.Password == nil || *r.Password == "":
		return new(string), nil
	case len(*r.Password) < 8:
		return nil, huma.Error422UnprocessableEntity("Use a password with at least 8 characters.")
	}
	hash, err := auth.Hash(ctx, *r.Password)
	return &hash, err
}

type createLinkInput struct {
	Body struct {
		LinkRules
		BuildID uuid.UUID  `json:"buildId" doc:"A build of the app to share"`
		Latest  bool       `json:"latest,omitempty" doc:"Always serve the app's newest build instead of this one"`
		GroupID *uuid.UUID `json:"groupId,omitempty" doc:"Only let testers in this group open the link. They sign in with a link sent to their email."`
	}
}

func (a *API) createLink(ctx context.Context, in *createLinkInput) (*linkOutput, error) {
	c := callerFrom(ctx)
	b, err := a.Store.GetBuild(ctx, store.GetBuildParams{OrgID: c.OrgID, ID: in.Body.BuildID})
	if err != nil {
		return nil, a.fail("loading build", err)
	}
	if b.Status != "ready" || b.AppID == nil {
		return nil, huma.Error409Conflict("This build isn't ready to share.")
	}
	hash, err := in.Body.check(ctx, nil)
	if err != nil {
		return nil, a.fail("creating link", err)
	}
	if in.Body.GroupID != nil {
		if !a.Emails.Enabled() {
			return nil, errNoEmail
		}
		if *hash != "" {
			return nil, huma.Error422UnprocessableEntity("A link for a tester group doesn't need a password.")
		}
		if _, err := a.Store.GetGroup(ctx, store.GetGroupParams{OrgID: c.OrgID, ID: *in.Body.GroupID}); err != nil {
			return nil, a.fail("loading group", err)
		}
	} else if in.Body.Notify {
		return nil, errNotifyNeedsGroup
	}
	if in.Body.Notify && !in.Body.Latest {
		if err := canAnnounce(b); err != nil {
			return nil, err
		}
	}
	p := store.CreateLinkParams{ID: store.NewID(), OrgID: c.OrgID, Slug: install.NewSlug(), AppID: *b.AppID, CreatedBy: c.UserID,
		Name: strings.TrimSpace(in.Body.Name), PasswordHash: *hash, ExpiresAt: in.Body.ExpiresAt, InstallLimit: in.Body.InstallLimit,
		GroupID: in.Body.GroupID, Notify: in.Body.Notify}
	if !in.Body.Latest {
		p.BuildID = &b.ID
	}
	var l store.ShareLink
	err = a.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) (err error) {
		if l, err = q.CreateLink(ctx, p); err != nil || !l.Notify {
			return err
		}
		return a.Emails.Announce(ctx, tx, c.OrgID, b.ID, &l.ID)
	})
	if err != nil {
		return nil, a.fail("creating link", err)
	}
	return &linkOutput{a.toLink(l)}, nil
}

type updateLinkInput struct {
	ID   uuid.UUID `path:"id"`
	Body LinkRules
}

func (a *API) updateLink(ctx context.Context, in *updateLinkInput) (*linkOutput, error) {
	org := callerFrom(ctx).OrgID
	current, err := a.Store.GetLink(ctx, store.GetLinkParams{OrgID: org, ID: in.ID})
	if err != nil {
		return nil, a.fail("loading link", err)
	}
	if current.RevokedAt != nil {
		return nil, huma.Error409Conflict("This link is turned off. Create a new one instead.")
	}
	hash, err := in.Body.check(ctx, &current)
	if err != nil {
		return nil, a.fail("updating link", err)
	}
	if current.GroupID == nil && in.Body.Notify {
		return nil, errNotifyNeedsGroup
	}
	if current.GroupID != nil && hash != nil && *hash != "" {
		return nil, huma.Error422UnprocessableEntity("A link for a tester group doesn't need a password.")
	}
	// Turning email on tells the group right away, like creating the link with it.
	announce := in.Body.Notify && !current.Notify
	var b store.Build
	if announce {
		if current.BuildID != nil {
			b, err = a.Store.GetBuild(ctx, store.GetBuildParams{OrgID: org, ID: *current.BuildID})
			if err == nil {
				err = canAnnounce(b)
			}
		} else if b, err = a.Store.LatestReadyBuild(ctx, store.LatestReadyBuildParams{OrgID: org, AppID: &current.AppID}); store.IsNotFound(err) {
			announce, err = false, nil // every build was deleted; the next one is announced
		}
		if err != nil {
			return nil, a.fail("loading build", err)
		}
	}
	var l store.ShareLink
	err = a.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) (err error) {
		l, err = q.UpdateLink(ctx, store.UpdateLinkParams{OrgID: org, ID: in.ID, Name: strings.TrimSpace(in.Body.Name),
			PasswordHash: hash, ExpiresAt: in.Body.ExpiresAt, InstallLimit: in.Body.InstallLimit, Notify: in.Body.Notify})
		if err != nil || !announce {
			return err
		}
		return a.Emails.Announce(ctx, tx, org, b.ID, &l.ID)
	})
	if err != nil {
		return nil, a.fail("updating link", err)
	}
	return &linkOutput{a.toLink(l)}, nil
}

func (a *API) turnOffLink(ctx context.Context, in *idInput) (*struct{}, error) {
	n, err := a.Store.RevokeLink(ctx, store.RevokeLinkParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID})
	if err != nil {
		return nil, a.fail("turning off link", err)
	}
	if n == 0 {
		return nil, huma.Error404NotFound("Not found. It may have been deleted.")
	}
	return nil, nil
}
