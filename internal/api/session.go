package api

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/store"
	"github.com/shipbeta/shipbeta/internal/version"
)

const sessionTTL = 30 * 24 * time.Hour

var errNoEmail = huma.Error422UnprocessableEntity("This server can't send email yet. Whoever runs it needs to set SHIPBETA_SMTP_HOST.")

var errWrongPassword = huma.Error401Unauthorized("That email or password isn't right.")

var errTooMany = huma.Error429TooManyRequests("Too many attempts. Wait 15 minutes, then try again.")

type User struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

type Session struct {
	SetupNeeded    bool   `json:"setupNeeded" doc:"True until the first account exists"`
	User           *User  `json:"user,omitempty" doc:"Left out when signed out"`
	Organization   string `json:"organization,omitempty"`
	Role           string `json:"role,omitempty" enum:"owner,admin,developer,viewer"`
	SupportsIOS    bool   `json:"supportsIos" doc:"False when the public address isn't HTTPS, so iPhones can't install"`
	InstallNote    string `json:"installNote,omitempty" doc:"Shown to testers on every install page"`
	Version        string `json:"version,omitempty" doc:"The version of ShipBeta, for people who are signed in"`
	SourceURL      string `json:"sourceUrl" doc:"Where to get the source code of this server"`
	CanEmail       bool   `json:"canEmail" doc:"True when the server can send email"`
	MaxUploadBytes int64  `json:"maxUploadBytes"`
}

type sessionOutput struct{ Body Session }

type signedInOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      Session
}

func (a *API) sessionRoutes(h huma.API) {
	register(h, op{"get-session", http.MethodGet, "/session", "See who is signed in", "", 0}, a.getSession)
	register(h, op{"setup", http.MethodPost, "/setup", "Create the first account", "", http.StatusCreated}, a.setup)
	register(h, op{"sign-in", http.MethodPost, "/session", "Sign in", "", 0}, a.signIn)
	register(h, op{"sign-out", http.MethodDelete, "/session", "Sign out", "", 0}, a.signOut)
	register(h, op{"change-password", http.MethodPut, "/me/password", "Change your password", auth.Viewer, 0}, a.changePassword)
	register(h, op{"request-password-reset", http.MethodPost, "/password-reset", "Email a link to choose a new password", "", http.StatusAccepted}, a.requestReset)
	register(h, op{"reset-password", http.MethodPut, "/password-reset", "Choose a new password with an emailed link", "", 0}, a.resetPassword)
}

func (a *API) session(user *store.User, org store.Organization, role string) Session {
	s := Session{SupportsIOS: a.Config.SupportsIOS(), CanEmail: a.Emails.Enabled(), MaxUploadBytes: a.Config.MaxUploadBytes, Organization: org.Name, Role: role, SourceURL: a.Config.SourceURL}
	if user != nil {
		s.InstallNote, s.Version = org.InstallNote, version.String()
		s.User = &User{ID: user.ID, Name: user.Name, Email: user.Email}
	}
	return s
}

func (a *API) getSession(ctx context.Context, _ *struct{}) (*sessionOutput, error) {
	if c := callerFrom(ctx); c.UserID != nil {
		return &sessionOutput{a.session(&c.row.User, c.row.Organization, string(c.Role))}, nil
	}
	n, err := a.Store.CountUsers(ctx)
	if err != nil {
		return nil, a.fail("counting users", err)
	}
	s := a.session(nil, store.Organization{}, "")
	s.SetupNeeded = n == 0
	return &sessionOutput{s}, nil
}

func (a *API) cookie(value string, maxAge time.Duration) http.Cookie {
	age := int(maxAge.Seconds())
	if value == "" {
		age = -1
	}
	return http.Cookie{Name: a.cookieName(), Value: value, Path: "/", MaxAge: age, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: a.secureCookies()}
}

// startSession signs in a user whose password was just checked against
// user.PasswordHash. It fails if the password was changed in the meantime.
func (a *API) startSession(ctx context.Context, q *store.Queries, user store.User, org uuid.UUID) ([]http.Cookie, error) {
	token, hash := auth.NewSessionToken()
	n, err := q.CreateSession(ctx, store.CreateSessionParams{TokenHash: hash, UserID: user.ID, OrgID: org,
		ExpiresAt: time.Now().Add(sessionTTL), PasswordHash: user.PasswordHash})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errWrongPassword
	}
	known, err := a.Access.Browser.Sign(access.Browser{User: user.ID, ID: rand.Text()}, browserTTL)
	if err != nil {
		return nil, err
	}
	browser := a.cookie(known, browserTTL)
	browser.Name += "-known"
	return []http.Cookie{a.cookie(token, sessionTTL), browser}, nil
}

const browserTTL = 365 * 24 * time.Hour

// attemptKeys returns what to count guesses at an account's password under: from
// this address, and from everywhere. A browser where this person signed in before
// counts on its own, so strangers guessing elsewhere can't lock them out.
func (a *API) attemptKeys(c clientInfo, email string, user uuid.UUID) (here, everywhere string) {
	if id := a.knownBrowser(c.cookie(a.cookieName()+"-known"), user); id != "" {
		return "browser|" + id, "browser|" + id
	}
	return c.ip(a.Config.ClientIPHeader) + "|" + email, email
}

// knownBrowser returns an ID if this user signed in from this browser before.
func (a *API) knownBrowser(cookie string, user uuid.UUID) string {
	var b access.Browser
	if cookie == "" || a.Access.Browser.Verify(cookie, &b) != nil || b.User != user {
		return ""
	}
	return b.ID
}

// clientInfo is filled in by Huma before the handler runs.
type clientInfo struct {
	ip     func(header string) string
	cookie func(name string) string
}

func (c *clientInfo) Resolve(ctx huma.Context) []error {
	r := &http.Request{RemoteAddr: ctx.RemoteAddr(), Header: http.Header{}}
	ctx.EachHeader(r.Header.Add)
	c.ip = func(name string) string { return auth.ClientIP(r, name) }
	c.cookie = func(name string) string {
		if k, err := r.Cookie(name); err == nil {
			return k.Value
		}
		return ""
	}
	return nil
}

type setupInput struct {
	clientInfo
	Body struct {
		Code         string `json:"code" maxLength:"500" doc:"The server's SHIPBETA_ADMIN_TOKEN, which proves you run it"`
		Organization string `json:"organization" minLength:"1" maxLength:"100"`
		Name         string `json:"name" minLength:"1" maxLength:"100"`
		Email        string `json:"email" format:"email" maxLength:"254"`
		Password     string `json:"password" minLength:"10" maxLength:"200"`
	}
}

func (a *API) setup(ctx context.Context, in *setupInput) (*signedInOutput, error) {
	key := in.ip(a.Config.ClientIPHeader)
	if !a.setupTries.Allow(key) {
		return nil, errTooMany
	}
	b := in.Body
	if !a.isAdminToken(strings.TrimSpace(b.Code)) {
		return nil, huma.Error403Forbidden("That setup code isn't right. Use the value of SHIPBETA_ADMIN_TOKEN from your server's settings.")
	}
	a.setupTries.Reset(key)
	hash, err := auth.Hash(ctx, b.Password)
	if err != nil {
		return nil, a.fail("setting up", err)
	}
	out := &signedInOutput{}
	err = a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		if err := q.LockSetup(ctx); err != nil {
			return err
		}
		if n, err := q.CountUsers(ctx); err != nil {
			return err
		} else if n > 0 {
			return huma.Error409Conflict("ShipBeta is already set up. Sign in instead.")
		}
		if err := q.RenameOrganization(ctx, store.RenameOrganizationParams{ID: a.DefaultOrg, Name: strings.TrimSpace(b.Organization)}); err != nil {
			return err
		}
		u, err := q.CreateUser(ctx, store.CreateUserParams{ID: store.NewID(), Email: b.Email, Name: strings.TrimSpace(b.Name), PasswordHash: hash})
		if err != nil {
			return err
		}
		if err := q.CreateMembership(ctx, store.CreateMembershipParams{OrgID: a.DefaultOrg, UserID: u.ID, Role: string(auth.Owner)}); err != nil {
			return err
		}
		out.SetCookie, err = a.startSession(ctx, q, u, a.DefaultOrg)
		out.Body = a.session(&u, store.Organization{Name: strings.TrimSpace(b.Organization)}, string(auth.Owner))
		return err
	})
	if err != nil {
		return nil, a.fail("setting up", err)
	}
	return out, nil
}

type signInInput struct {
	clientInfo
	Body struct {
		Email    string `json:"email" maxLength:"254"`
		Password string `json:"password" maxLength:"200"`
	}
}

func (a *API) signIn(ctx context.Context, in *signInInput) (*signedInOutput, error) {
	email := strings.ToLower(strings.TrimSpace(in.Body.Email))
	ip := in.ip(a.Config.ClientIPHeader)
	if !a.addresses.Allow(ip) {
		return nil, errTooMany
	}
	u, err := a.Store.UserByEmail(ctx, email)
	if err != nil && !store.IsNotFound(err) {
		return nil, a.fail("signing in", err)
	}
	key, account := a.attemptKeys(in.clientInfo, email, u.ID)
	if !a.signIns.Allow(key) || !a.accounts.Allow(account) {
		return nil, errTooMany
	}
	// Runs for unknown accounts too, so the timing doesn't reveal who has one.
	if ok, err := auth.CheckPassword(ctx, u.PasswordHash, in.Body.Password); err != nil {
		return nil, a.fail("signing in", err)
	} else if !ok {
		return nil, errWrongPassword
	}
	a.addresses.Undo(ip)
	a.signIns.Reset(key)
	a.accounts.Reset(account)
	m, err := a.Store.FirstMembership(ctx, u.ID)
	if store.IsNotFound(err) {
		return nil, huma.Error403Forbidden("Your account isn't part of an organization anymore.")
	} else if err != nil {
		return nil, a.fail("signing in", err)
	}
	cookies, err := a.startSession(ctx, a.Store.Queries, u, m.OrgID)
	if err != nil {
		return nil, a.fail("signing in", err)
	}
	row, err := a.Store.SessionByToken(ctx, auth.HashToken(cookies[0].Value))
	if err != nil {
		return nil, a.fail("signing in", err)
	}
	return &signedInOutput{SetCookie: cookies, Body: a.session(&row.User, row.Organization, row.Role)}, nil
}

type signedOutOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

func (a *API) signOut(ctx context.Context, _ *struct{}) (*signedOutOutput, error) {
	if c := callerFrom(ctx); c.token != nil {
		if err := a.Store.DeleteSession(ctx, c.token); err != nil {
			return nil, a.fail("signing out", err)
		}
	}
	return &signedOutOutput{a.cookie("", 0)}, nil
}

type changePasswordInput struct {
	Body struct {
		Current string `json:"current" maxLength:"200"`
		New     string `json:"new" minLength:"10" maxLength:"200"`
	}
}

func (a *API) changePassword(ctx context.Context, in *changePasswordInput) (*struct{}, error) {
	c := callerFrom(ctx)
	if c.UserID == nil {
		return nil, huma.Error403Forbidden("Sign in with your account to change its password.")
	}
	key := "password|" + c.UserID.String()
	if !a.signIns.Allow(key) {
		return nil, errTooMany
	}
	if ok, err := auth.CheckPassword(ctx, c.row.User.PasswordHash, in.Body.Current); err != nil {
		return nil, a.fail("changing password", err)
	} else if !ok {
		return nil, huma.Error422UnprocessableEntity("Your current password isn't right.")
	}
	hash, err := auth.Hash(ctx, in.Body.New)
	if err != nil {
		return nil, a.fail("changing password", err)
	}
	err = a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		n, err := q.ReplaceUserPassword(ctx, store.ReplaceUserPasswordParams{ID: *c.UserID, PasswordHash: hash, OldHash: c.row.User.PasswordHash})
		if err != nil {
			return err
		}
		if n == 0 {
			return huma.Error409Conflict("Your password was just changed somewhere else. Sign in again.")
		}
		return q.DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: *c.UserID, TokenHash: c.token})
	})
	if err != nil {
		return nil, a.fail("changing password", err)
	}
	return nil, nil
}

type requestResetInput struct {
	clientInfo
	Body struct {
		Email string `json:"email" maxLength:"254"`
	}
}

// requestReset answers the same whether or not the account exists.
func (a *API) requestReset(ctx context.Context, in *requestResetInput) (*struct{}, error) {
	if !a.Emails.Enabled() {
		return nil, errNoEmail
	}
	email := strings.ToLower(strings.TrimSpace(in.Body.Email))
	if !a.resets.Allow(in.ip(a.Config.ClientIPHeader)) {
		return nil, errTooMany
	}
	if a.resets.Allow("email|" + email) {
		if err := a.Emails.PasswordReset(ctx, email); err != nil {
			return nil, a.fail("requesting password reset", err)
		}
	}
	return nil, nil
}

type resetPasswordInput struct {
	clientInfo
	Body struct {
		Token    string `json:"token" maxLength:"1000"`
		Password string `json:"password" minLength:"10" maxLength:"200"`
	}
}

func (a *API) resetPassword(ctx context.Context, in *resetPasswordInput) (*struct{}, error) {
	gone := huma.Error404NotFound("This link has expired or was already used. Ask for a new one on the sign-in page.")
	var r access.Reset
	if a.Access.Reset.Verify(in.Body.Token, &r) != nil {
		return nil, gone
	}
	u, err := a.Store.UserByID(ctx, r.User)
	if store.IsNotFound(err) || err == nil && u.ResetVersion != r.Version {
		return nil, gone
	} else if err != nil {
		return nil, a.fail("resetting password", err)
	}
	hash, err := auth.Hash(ctx, in.Body.Password)
	if err != nil {
		return nil, a.fail("resetting password", err)
	}
	err = a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		n, err := q.UseResetLink(ctx, store.UseResetLinkParams{ID: u.ID, PasswordHash: hash, ResetVersion: r.Version})
		if err != nil {
			return err
		}
		if n == 0 {
			return gone
		}
		return q.DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: u.ID, TokenHash: []byte{}})
	})
	if err != nil {
		return nil, a.fail("resetting password", err)
	}
	// Earlier wrong guesses shouldn't lock out the new password.
	email := strings.ToLower(u.Email)
	a.signIns.Reset(in.ip(a.Config.ClientIPHeader) + "|" + email)
	a.accounts.Reset(email)
	key, account := a.attemptKeys(in.clientInfo, email, u.ID)
	a.signIns.Reset(key)
	a.accounts.Reset(account)
	return nil, nil
}
