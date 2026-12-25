// Package api is the REST API. Huma generates the OpenAPI document from the
// types here; it is served at /api/openapi.json.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/builds"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

type API struct {
	Store      *store.Store
	Builds     *builds.Service
	Install    *install.Handler
	OrgID      uuid.UUID // the only organization until accounts exist
	AdminToken string
	Log        *slog.Logger
}

type Build struct {
	ID          uuid.UUID  `json:"id"`
	AppID       *uuid.UUID `json:"appId,omitempty" doc:"Set once the build is ready"`
	Status      string     `json:"status" enum:"processing,ready,failed"`
	Error       string     `json:"error,omitempty" doc:"Why processing failed"`
	FileName    string     `json:"fileName"`
	SizeBytes   int64      `json:"sizeBytes"`
	SHA256      string     `json:"sha256,omitempty"`
	Name        string     `json:"name,omitempty"`
	Version     string     `json:"version,omitempty"`
	BuildNumber string     `json:"buildNumber,omitempty"`
	MinOS       string     `json:"minOs,omitempty" doc:"iOS version or Android API level"`
	Signing     string     `json:"signing,omitempty" doc:"iOS only: ad_hoc, development, enterprise, app_store or none"`
	Notes       string     `json:"notes,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

func toBuild(b store.Build) Build {
	return Build{ID: b.ID, AppID: b.AppID, Status: b.Status, Error: b.Error, FileName: b.FileName,
		SizeBytes: b.SizeBytes, SHA256: b.Sha256, Name: b.Name, Version: b.Version, BuildNumber: b.BuildNumber,
		MinOS: b.MinOs, Signing: b.Signing, Notes: b.Notes, CreatedAt: b.CreatedAt}
}

type UploadPart struct {
	Number int32  `json:"number"`
	Size   int64  `json:"size" doc:"Exact number of bytes to send"`
	URL    string `json:"url" doc:"PUT the bytes here and keep the ETag response header"`
}

type buildOutput struct{ Body Build }

func (a *API) authorized(header string) bool {
	token, ok := strings.CutPrefix(header, "Bearer ")
	got, want := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(a.AdminToken))
	return ok && subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func (a *API) Routes(r chi.Router) {
	cfg := huma.DefaultConfig("ShipBeta API", "0.1.0")
	cfg.OpenAPIPath, cfg.DocsPath, cfg.SchemasPath = "/api/openapi", "/api/docs", "/api/schemas"
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{"token": {Type: "http", Scheme: "bearer"}}
	h := humachi.New(r, cfg)
	v1 := huma.NewGroup(h, "/api/v1")
	v1.UseSimpleModifier(func(op *huma.Operation) { op.Security = []map[string][]string{{"token": {}}} })
	v1.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if !a.authorized(ctx.Header("Authorization")) {
			huma.WriteErr(h, ctx, http.StatusUnauthorized, "Missing or invalid API token.")
			return
		}
		next(ctx)
	})

	huma.Register(v1, huma.Operation{OperationID: "create-upload", Method: http.MethodPost, Path: "/uploads",
		Summary: "Start an upload", DefaultStatus: http.StatusCreated}, a.createUpload)
	huma.Register(v1, huma.Operation{OperationID: "complete-upload", Method: http.MethodPost, Path: "/uploads/{id}/complete",
		Summary: "Finish an upload and create a build", DefaultStatus: http.StatusCreated}, a.completeUpload)
	huma.Register(v1, huma.Operation{OperationID: "cancel-upload", Method: http.MethodDelete, Path: "/uploads/{id}",
		Summary: "Cancel an upload"}, a.cancelUpload)
	huma.Register(v1, huma.Operation{OperationID: "get-build", Method: http.MethodGet, Path: "/builds/{id}",
		Summary: "Get a build"}, a.getBuild)
	huma.Register(v1, huma.Operation{OperationID: "create-link", Method: http.MethodPost, Path: "/links",
		Summary: "Create an install link", DefaultStatus: http.StatusCreated}, a.createLink)
	huma.Register(v1, huma.Operation{OperationID: "revoke-link", Method: http.MethodDelete, Path: "/links/{id}",
		Summary: "Turn off an install link"}, a.revokeLink)

	// Registered directly so the body streams to disk instead of into memory.
	r.Put("/api/v1/builds", a.putBuild)
}

func (a *API) fail(msg string, err error) error {
	var be *builds.Error
	if errors.Is(err, builds.ErrUploadClosed) {
		return huma.Error404NotFound(builds.ErrUploadClosed.Msg)
	}
	if errors.As(err, &be) {
		return huma.Error422UnprocessableEntity(be.Msg)
	}
	a.Log.Error(msg, "err", err)
	return huma.Error500InternalServerError("Something went wrong.")
}

type createUploadInput struct {
	Body struct {
		FileName  string `json:"fileName" minLength:"1" maxLength:"255"`
		SizeBytes int64  `json:"sizeBytes" minimum:"1"`
		Notes     string `json:"notes,omitempty" maxLength:"10000" doc:"What changed, shown to testers"`
	}
}

type createUploadOutput struct {
	Body struct {
		ID        uuid.UUID    `json:"id"`
		Parts     []UploadPart `json:"parts"`
		ExpiresAt time.Time    `json:"expiresAt"`
	}
}

func (a *API) createUpload(ctx context.Context, in *createUploadInput) (*createUploadOutput, error) {
	u, parts, err := a.Builds.StartUpload(ctx, a.OrgID, in.Body.FileName, in.Body.Notes, in.Body.SizeBytes)
	if err != nil {
		return nil, a.fail("starting upload", err)
	}
	out := &createUploadOutput{}
	out.Body.ID, out.Body.ExpiresAt = u.ID, u.ExpiresAt
	for _, p := range parts {
		out.Body.Parts = append(out.Body.Parts, UploadPart(p))
	}
	return out, nil
}

type completeUploadInput struct {
	ID   uuid.UUID `path:"id"`
	Body struct {
		Parts []struct {
			Number int32  `json:"number" minimum:"1" maximum:"10000"`
			ETag   string `json:"etag" minLength:"1" maxLength:"200"`
		} `json:"parts" minItems:"1" maxItems:"10000" doc:"Every part, in order"`
	}
}

func (a *API) completeUpload(ctx context.Context, in *completeUploadInput) (*buildOutput, error) {
	parts := make([]storage.Part, len(in.Body.Parts))
	for i, p := range in.Body.Parts {
		if p.Number != int32(i+1) {
			return nil, huma.Error422UnprocessableEntity("List every part once, in order.")
		}
		parts[i] = storage.Part{Number: p.Number, ETag: p.ETag}
	}
	b, err := a.Builds.CompleteUpload(ctx, a.OrgID, in.ID, parts)
	if err != nil {
		return nil, a.fail("completing upload", err)
	}
	return &buildOutput{toBuild(b)}, nil
}

type idInput struct {
	ID uuid.UUID `path:"id"`
}

func (a *API) cancelUpload(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := a.Builds.AbortUpload(ctx, a.OrgID, in.ID); err != nil {
		return nil, a.fail("cancelling upload", err)
	}
	return nil, nil
}

func (a *API) getBuild(ctx context.Context, in *idInput) (*buildOutput, error) {
	b, err := a.Store.GetBuild(ctx, store.GetBuildParams{OrgID: a.OrgID, ID: in.ID})
	if store.IsNotFound(err) {
		return nil, huma.Error404NotFound("Build not found.")
	} else if err != nil {
		return nil, a.fail("loading build", err)
	}
	return &buildOutput{toBuild(b)}, nil
}

type createLinkInput struct {
	Body struct {
		BuildID        uuid.UUID `json:"buildId" doc:"A build of the app to share"`
		Latest         bool      `json:"latest,omitempty" doc:"Always serve the app's newest build instead of this one"`
		ExpiresInHours int       `json:"expiresInHours,omitempty" minimum:"1" maximum:"87600" doc:"Leave out for a link that doesn't expire"`
	}
}

type createLinkOutput struct {
	Body struct {
		ID        uuid.UUID  `json:"id"`
		URL       string     `json:"url"`
		ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	}
}

func (a *API) createLink(ctx context.Context, in *createLinkInput) (*createLinkOutput, error) {
	b, err := a.Store.GetBuild(ctx, store.GetBuildParams{OrgID: a.OrgID, ID: in.Body.BuildID})
	if store.IsNotFound(err) {
		return nil, huma.Error404NotFound("Build not found.")
	} else if err != nil {
		return nil, a.fail("loading build", err)
	}
	if b.Status != "ready" || b.AppID == nil {
		return nil, huma.Error409Conflict("This build isn't ready to share.")
	}
	p := store.CreateLinkParams{ID: store.NewID(), OrgID: a.OrgID, Slug: install.NewSlug(), AppID: *b.AppID}
	if !in.Body.Latest {
		p.BuildID = &b.ID
	}
	if h := in.Body.ExpiresInHours; h > 0 {
		t := time.Now().Add(time.Duration(h) * time.Hour)
		p.ExpiresAt = &t
	}
	link, err := a.Store.CreateLink(ctx, p)
	if err != nil {
		return nil, a.fail("creating link", err)
	}
	out := &createLinkOutput{}
	out.Body.ID, out.Body.URL, out.Body.ExpiresAt = link.ID, a.Install.LinkURL(link.Slug), link.ExpiresAt
	return out, nil
}

func (a *API) revokeLink(ctx context.Context, in *idInput) (*struct{}, error) {
	n, err := a.Store.RevokeLink(ctx, store.RevokeLinkParams{OrgID: a.OrgID, ID: in.ID})
	if err != nil {
		return nil, a.fail("revoking link", err)
	}
	if n == 0 {
		return nil, huma.Error404NotFound("Link not found.")
	}
	return nil, nil
}

// putBuild is the one-request upload:
//
//	curl -T app.apk -H "Authorization: Bearer $TOKEN" "$URL/api/v1/builds?fileName=app.apk"
func (a *API) putBuild(w http.ResponseWriter, r *http.Request) {
	respond := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	fail := func(err error) {
		var se huma.StatusError
		if !errors.As(err, &se) {
			se = huma.Error500InternalServerError("Something went wrong.")
		}
		respond(se.GetStatus(), se)
	}
	if !a.authorized(r.Header.Get("Authorization")) {
		fail(huma.Error401Unauthorized("Missing or invalid API token."))
		return
	}
	name, notes := r.URL.Query().Get("fileName"), r.URL.Query().Get("notes")
	if name == "" {
		name = "upload"
	}
	if len(name) > 255 || len(notes) > 10_000 {
		fail(huma.Error422UnprocessableEntity("fileName or notes is too long."))
		return
	}
	b, err := a.Builds.UploadStream(r.Context(), a.OrgID, name, notes, r.Body)
	if err != nil {
		fail(a.fail("storing upload", err))
		return
	}
	respond(http.StatusCreated, toBuild(b))
}
