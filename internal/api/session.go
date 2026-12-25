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
	"github.com/shipbeta/shipbeta/internal/store"
)

const sessionTTL = 30 * 24 * time.Hour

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
	MaxUploadBytes int64  `json:"maxUploadBytes"`
}

type sessionOutput struct{ Body Session }

type signedInOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      Session
}

func (a *API) sessionRoutes(h huma.API) {
	register(h, op{"get-session", http.MethodGet, "/session", "See who is signed in", "", 0}, a.getSession)
	register(h, op{"setup", http.MethodPost, "/setup", "Create the first account", "", http.StatusCreated}, a.setup)
	register(h, op{"sign-in", http.MethodPost, "/session", "Sign in", "", 0}, a.signIn)
	register(h, op{"sign-out", http.MethodDelete, "/session", "Sign out", "", 0}, a.signOut)
	register(h, op{"change-password", http.MethodPut, "/me/password", "Change your password", auth.Viewer, 0}, a.changePassword)
}

func (a *API) session(user *store.User, org, role string) Session {
	s := Session{SupportsIOS: a.Config.SupportsIOS(), MaxUploadBytes: a.Config.MaxUploadBytes, Organization: org, Role: role}
	if user != nil {
		s.User = &User{ID: user.ID, Name: user.Name, Email: user.Email}
	}
	return s
}

func (a *API) getSession(ctx context.Context, _ *struct{}) (*sessionOutput, error) {
	if c := callerFrom(ctx); c.UserID != nil {
		return &sessionOutput{a.session(&c.row.User, c.row.Organization.Name, string(c.Role))}, nil
	}
	n, err := a.Store.CountUsers(ctx)
	if err != nil {
		return nil, a.fail("counting users", err)
	}
	s := a.session(nil, "", "")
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

func (a *API) startSession(ctx context.Context, q *store.Queries, user, org uuid.UUID) (http.Cookie, error) {
	token, hash := auth.NewSessionToken()
	err := q.CreateSession(ctx, store.CreateSessionParams{TokenHash: hash, UserID: user, OrgID: org, ExpiresAt: time.Now().Add(sessionTTL)})
	return a.cookie(token, sessionTTL), err
}

// clientInfo is filled in by Huma before the handler runs.
type clientInfo struct{ ip func(header string) string }

func (c *clientInfo) Resolve(ctx huma.Context) []error {
	remote, header := ctx.RemoteAddr(), ctx.Header
	c.ip = func(name string) string {
		r := &http.Request{RemoteAddr: remote, Header: http.Header{}}
		if name != "" {
			r.Header.Set(name, header(name))
		}
		return auth.ClientIP(r, name)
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
		return nil, huma.Error429TooManyRequests("Too many attempts. Wait 15 minutes, then try again.")
	}
	b := in.Body
	if !a.isAdminToken(strings.TrimSpace(b.Code)) {
		return nil, huma.Error403Forbidden("That setup code isn't right. Use the value of SHIPBETA_ADMIN_TOKEN from your server's settings.")
	}
	a.setupTries.Reset(key)
	hash := auth.HashPassword(b.Password)
	out := &signedInOutput{}
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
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
		out.SetCookie, err = a.startSession(ctx, q, u.ID, a.DefaultOrg)
		out.Body = a.session(&u, strings.TrimSpace(b.Organization), string(auth.Owner))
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
	key := in.ip(a.Config.ClientIPHeader) + "|" + email
	if !a.signIns.Allow(key) || !a.accounts.Allow(email) {
		return nil, huma.Error429TooManyRequests("Too many attempts. Wait 15 minutes, then try again.")
	}
	u, err := a.Store.UserByEmail(ctx, email)
	if err != nil && !store.IsNotFound(err) {
		return nil, a.fail("signing in", err)
	}
	// Runs for unknown accounts too, so the timing doesn't reveal who has one.
	if !auth.CheckPassword(u.PasswordHash, in.Body.Password) {
		return nil, huma.Error401Unauthorized("That email or password isn't right.")
	}
	a.signIns.Reset(key)
	a.accounts.Reset(email)
	m, err := a.Store.FirstMembership(ctx, u.ID)
	if store.IsNotFound(err) {
		return nil, huma.Error403Forbidden("Your account isn't part of an organization anymore.")
	} else if err != nil {
		return nil, a.fail("signing in", err)
	}
	cookie, err := a.startSession(ctx, a.Store.Queries, u.ID, m.OrgID)
	if err != nil {
		return nil, a.fail("signing in", err)
	}
	row, err := a.Store.SessionByToken(ctx, auth.HashToken(cookie.Value))
	if err != nil {
		return nil, a.fail("signing in", err)
	}
	return &signedInOutput{SetCookie: cookie, Body: a.session(&row.User, row.Organization.Name, row.Role)}, nil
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
		return nil, huma.Error429TooManyRequests("Too many attempts. Wait 15 minutes, then try again.")
	}
	if !auth.CheckPassword(c.row.User.PasswordHash, in.Body.Current) {
		return nil, huma.Error422UnprocessableEntity("Your current password isn't right.")
	}
	a.signIns.Reset(key)
	hash := auth.HashPassword(in.Body.New)
	err := a.Store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		if err := q.SetUserPassword(ctx, store.SetUserPasswordParams{ID: *c.UserID, PasswordHash: hash}); err != nil {
			return err
		}
		return q.DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: *c.UserID, TokenHash: c.token})
	})
	if err != nil {
		return nil, a.fail("changing password", err)
	}
	return nil, nil
}
