// Package api is the REST API used by the dashboard and by scripts. Huma
// generates the OpenAPI document from the types here; it is served at
// /api/openapi.json.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/builds"
	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

type API struct {
	Store      *store.Store
	Builds     *builds.Service
	Install    *install.Handler
	Files      storage.Storage
	Access     *access.Signers
	Emails     *notify.Service
	Config     config.Config
	DefaultOrg uuid.UUID // the organization the admin token acts for
	Log        *slog.Logger

	signIns    *auth.Limiter // per address and account
	accounts   *auth.Limiter // per account, against guesses from many addresses
	setupTries *auth.Limiter
	resets     *auth.Limiter
	addresses  *auth.Limiter // all sign-ins from one address, against invented accounts
}

// caller is who a request acts for. UserID is nil for API tokens.
type caller struct {
	OrgID  uuid.UUID
	UserID *uuid.UUID
	Role   auth.Role
	token  []byte // hash of the session cookie, if one was used
	row    store.SessionByTokenRow
}

type callerKey struct{}

func callerFrom(ctx context.Context) caller { c, _ := ctx.Value(callerKey{}).(caller); return c }

func (a *API) secureCookies() bool { return strings.HasPrefix(a.Config.PublicURL, "https://") }

func (a *API) cookieName() string {
	if a.secureCookies() {
		return "__Host-shipbeta" // browsers only accept this name over HTTPS from this exact host
	}
	return "shipbeta_session"
}

func (a *API) isAdminToken(token string) bool {
	got, want := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(a.Config.AdminToken))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// identify returns ok = false when the request carries no valid credentials.
func (a *API) identify(ctx context.Context, authorization, cookie string) (c caller, ok bool, err error) {
	if authorization != "" { // an explicit token wins, and a bad one is never ignored
		token, found := strings.CutPrefix(authorization, "Bearer ")
		if !found {
			return c, false, nil
		}
		if a.isAdminToken(token) {
			return caller{OrgID: a.DefaultOrg, Role: auth.Admin}, true, nil
		}
		t, err := a.Store.APITokenByHash(ctx, auth.HashToken(token))
		if store.IsNotFound(err) {
			return c, false, nil
		} else if err != nil {
			return c, false, err
		}
		if err := a.Store.TouchAPIToken(ctx, store.TouchAPITokenParams{OrgID: t.OrgID, ID: t.ID}); err != nil {
			a.Log.Error("recording token use", "err", err)
		}
		return caller{OrgID: t.OrgID, Role: auth.Role(t.Role)}, true, nil
	}
	if cookie == "" {
		return c, false, nil
	}
	hash := auth.HashToken(cookie)
	row, err := a.Store.SessionByToken(ctx, hash)
	if store.IsNotFound(err) {
		return c, false, nil
	} else if err != nil {
		return c, false, err
	}
	return caller{OrgID: row.Organization.ID, UserID: &row.User.ID, Role: auth.Role(row.Role), token: hash, row: row}, true, nil
}

const roleKey = "role"

// op describes one endpoint. An empty role makes it public.
type op struct {
	id, method, path, summary string
	role                      auth.Role
	status                    int
}

func register[I, O any](h huma.API, o op, handler func(context.Context, *I) (*O, error)) {
	operation := huma.Operation{OperationID: o.id, Method: o.method, Path: "/api/v1" + o.path, Summary: o.summary,
		DefaultStatus: o.status, Metadata: map[string]any{roleKey: o.role}}
	if o.role != "" {
		operation.Security = []map[string][]string{{"token": {}}, {"session": {}}}
		operation.Description = "Needs at least the " + string(o.role) + " role."
	}
	huma.Register(h, operation, handler)
}

func (a *API) Routes(r chi.Router) huma.API {
	a.signIns = auth.NewLimiter(10, 15*time.Minute)
	a.accounts = auth.NewLimiter(100, 15*time.Minute)
	a.setupTries = auth.NewLimiter(10, 15*time.Minute)
	a.resets = auth.NewLimiter(5, 15*time.Minute)
	a.addresses = auth.NewLimiter(100, 15*time.Minute)

	cfg := huma.DefaultConfig("ShipBeta API", "0.2.0")
	cfg.OpenAPIPath, cfg.DocsPath, cfg.SchemasPath = "/api/openapi", "/api/docs", ""
	cfg.CreateHooks = nil // leaves out the "$schema" field in every response
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"token":   {Type: "http", Scheme: "bearer"},
		"session": {Type: "apiKey", In: "cookie", Name: a.cookieName()},
	}
	h := humachi.New(r, cfg)
	h.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		cookie := ""
		if c, err := huma.ReadCookie(ctx, a.cookieName()); err == nil {
			cookie = c.Value
		}
		c, ok, err := a.identify(ctx.Context(), ctx.Header("Authorization"), cookie)
		if err != nil {
			a.Log.Error("checking credentials", "err", err)
			huma.WriteErr(h, ctx, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		need, known := ctx.Operation().Metadata[roleKey].(auth.Role)
		switch {
		case !known: // a new endpoint that forgot to declare a role must not be open
			huma.WriteErr(h, ctx, http.StatusForbidden, "Not allowed.")
			return
		case need != "" && !ok:
			huma.WriteErr(h, ctx, http.StatusUnauthorized, "Sign in first.")
			return
		case need != "" && !c.Role.Allows(need):
			huma.WriteErr(h, ctx, http.StatusForbidden, "Your role doesn't allow this.")
			return
		}
		next(huma.WithValue(ctx, callerKey{}, c))
	})

	a.sessionRoutes(h)
	a.appRoutes(h)
	a.uploadRoutes(h)
	a.linkRoutes(h)
	a.teamRoutes(h)
	a.tokenRoutes(h)
	a.testerRoutes(h)
	a.deviceRoutes(h)

	// These stream, so they are registered without Huma.
	r.Put("/api/v1/builds", a.withRole(auth.Developer, a.putBuild))
	r.Get("/api/v1/builds/{id}/icon.png", a.withRole(auth.Viewer, a.buildIcon))
	r.Get("/api/v1/builds/{id}/download", a.withRole(auth.Viewer, a.buildDownload))
	r.HandleFunc("/api/*", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, huma.Error404NotFound("There's nothing at this address."))
	})
	return h
}

// withRole is the same check as the Huma middleware, for plain handlers.
func (a *API) withRole(need auth.Role, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie := ""
		if c, err := r.Cookie(a.cookieName()); err == nil {
			cookie = c.Value
		}
		c, ok, err := a.identify(r.Context(), r.Header.Get("Authorization"), cookie)
		switch {
		case err != nil:
			writeError(w, a.fail("checking credentials", err))
		case !ok:
			writeError(w, huma.Error401Unauthorized("Sign in first."))
		case !c.Role.Allows(need):
			writeError(w, huma.Error403Forbidden("Your role doesn't allow this."))
		default:
			next(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
		}
	}
}

// fail turns an internal error into a safe response and logs the rest.
func (a *API) fail(doing string, err error) error {
	var be *builds.Error
	var se huma.StatusError
	switch {
	case errors.As(err, &se):
		return se
	case errors.Is(err, auth.ErrBusy):
		return huma.Error503ServiceUnavailable("The server is busy. Try again in a moment.")
	case errors.Is(err, builds.ErrUploadClosed):
		return huma.Error404NotFound(builds.ErrUploadClosed.Msg)
	case errors.As(err, &be):
		return huma.Error422UnprocessableEntity(be.Msg)
	case store.IsNotFound(err):
		return huma.Error404NotFound("Not found. It may have been deleted.")
	}
	if !errors.Is(err, context.Canceled) { // the visitor left before the answer was ready
		a.Log.Error(doing, "err", err)
	}
	return huma.Error500InternalServerError("Something went wrong.")
}

func isDuplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

type idInput struct {
	ID uuid.UUID `path:"id"`
}
