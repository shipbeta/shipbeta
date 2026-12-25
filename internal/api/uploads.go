package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/storage"
)

type UploadPart struct {
	Number int32  `json:"number"`
	Size   int64  `json:"size" doc:"Exact number of bytes to send"`
	URL    string `json:"url" doc:"PUT the bytes here and keep the ETag response header"`
}

func (a *API) uploadRoutes(h huma.API) {
	register(h, op{"create-upload", http.MethodPost, "/uploads", "Start an upload", auth.Developer, http.StatusCreated}, a.createUpload)
	register(h, op{"complete-upload", http.MethodPost, "/uploads/{id}/complete", "Finish an upload and create a build", auth.Developer, http.StatusCreated}, a.completeUpload)
	register(h, op{"cancel-upload", http.MethodDelete, "/uploads/{id}", "Cancel an upload", auth.Developer, 0}, a.cancelUpload)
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
		ID        uuid.UUID    `json:"id" doc:"Also the ID of the build this upload creates"`
		Parts     []UploadPart `json:"parts"`
		ExpiresAt time.Time    `json:"expiresAt"`
	}
}

func (a *API) createUpload(ctx context.Context, in *createUploadInput) (*createUploadOutput, error) {
	c := callerFrom(ctx)
	u, parts, err := a.Builds.StartUpload(ctx, c.OrgID, c.UserID, in.Body.FileName, in.Body.Notes, in.Body.SizeBytes)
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
	b, err := a.Builds.CompleteUpload(ctx, callerFrom(ctx).OrgID, in.ID, parts)
	if err != nil {
		return nil, a.fail("completing upload", err)
	}
	return &buildOutput{toBuild(b)}, nil
}

func (a *API) cancelUpload(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := a.Builds.AbortUpload(ctx, callerFrom(ctx).OrgID, in.ID); err != nil {
		return nil, a.fail("cancelling upload", err)
	}
	return nil, nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, err error) {
	var se huma.StatusError
	if !errors.As(err, &se) {
		se = huma.Error500InternalServerError("Something went wrong.")
	}
	writeJSON(w, se.GetStatus(), se)
}

// putBuild is the one-request upload:
//
//	curl -T app.apk -H "Authorization: Bearer $TOKEN" "$URL/api/v1/builds?fileName=app.apk"
func (a *API) putBuild(w http.ResponseWriter, r *http.Request) {
	name, notes := r.URL.Query().Get("fileName"), r.URL.Query().Get("notes")
	if name == "" {
		name = "upload"
	}
	if len(name) > 255 || len(notes) > 10_000 {
		writeError(w, huma.Error422UnprocessableEntity("fileName or notes is too long."))
		return
	}
	c := callerFrom(r.Context())
	b, err := a.Builds.UploadStream(r.Context(), c.OrgID, c.UserID, name, notes, r.Body)
	if err != nil {
		writeError(w, a.fail("storing upload", err))
		return
	}
	writeJSON(w, http.StatusCreated, toBuild(b))
}
