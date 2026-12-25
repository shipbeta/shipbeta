package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/install"
	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

type Build struct {
	ID               uuid.UUID  `json:"id"`
	AppID            *uuid.UUID `json:"appId,omitempty" doc:"Set once the build is ready"`
	Status           string     `json:"status" enum:"processing,ready,failed"`
	Error            string     `json:"error,omitempty" doc:"Why processing failed"`
	FileName         string     `json:"fileName"`
	SizeBytes        int64      `json:"sizeBytes"`
	SHA256           string     `json:"sha256,omitempty"`
	Name             string     `json:"name,omitempty"`
	Version          string     `json:"version,omitempty"`
	BuildNumber      string     `json:"buildNumber,omitempty"`
	MinOS            string     `json:"minOs,omitempty" doc:"iOS version or Android API level"`
	Signing          string     `json:"signing,omitempty" enum:"ad_hoc,development,enterprise,app_store,none" doc:"iOS only"`
	ProfileExpiresAt *time.Time `json:"profileExpiresAt,omitempty" doc:"iOS only"`
	InstallProblem   string     `json:"installProblem,omitempty" doc:"Why phones will refuse this build, if that is already known"`
	HasIcon          bool       `json:"hasIcon"`
	Notes            string     `json:"notes,omitempty"`
	InstallCount     int64      `json:"installCount" doc:"Installs started from share links"`
	Devices          *Coverage  `json:"devices,omitempty" doc:"Ad Hoc and Development builds only, when devices are registered"`
	CreatedAt        time.Time  `json:"createdAt"`
}

type Coverage struct {
	Registered int64 `json:"registered" doc:"Devices registered in your organization"`
	Included   int64 `json:"included" doc:"How many of them can install this build"`
}

func toBuild(b store.Build) Build {
	return Build{ID: b.ID, AppID: b.AppID, Status: b.Status, Error: b.Error, FileName: b.FileName,
		SizeBytes: b.SizeBytes, SHA256: b.Sha256, Name: b.Name, Version: b.Version, BuildNumber: b.BuildNumber,
		MinOS: b.MinOs, Signing: b.Signing, ProfileExpiresAt: b.ProfileExpiresAt, InstallProblem: parser.InstallProblem(b.Signing, b.ProfileExpiresAt, time.Now()), HasIcon: b.IconKey != "",
		Notes: b.Notes, CreatedAt: b.CreatedAt}
}

// withCounts converts builds and fills in their installs and devices.
func (a *API) withCounts(ctx context.Context, rows ...store.Build) ([]Build, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, b := range rows {
		ids[i] = b.ID
	}
	counts, err := a.Store.CountInstalls(ctx, store.CountInstallsParams{OrgID: callerFrom(ctx).OrgID, BuildIds: ids})
	if err != nil {
		return nil, err
	}
	installs := make(map[uuid.UUID]int64, len(counts))
	for _, c := range counts {
		installs[c.BuildID] = c.Installs
	}
	covered, err := a.Store.DeviceCoverage(ctx, store.DeviceCoverageParams{OrgID: callerFrom(ctx).OrgID, BuildIds: ids})
	if err != nil {
		return nil, err
	}
	coverage := make(map[uuid.UUID]*Coverage, len(covered))
	for _, c := range covered {
		coverage[c.BuildID] = &Coverage{Registered: c.Registered, Included: c.Included}
	}
	out := make([]Build, len(rows))
	for i, b := range rows {
		out[i] = toBuild(b)
		out[i].InstallCount = installs[b.ID]
		out[i].Devices = coverage[b.ID]
	}
	return out, nil
}

func (a *API) oneBuild(ctx context.Context, b store.Build) (*buildOutput, error) {
	out, err := a.withCounts(ctx, b)
	if err != nil {
		return nil, a.fail("counting installs", err)
	}
	return &buildOutput{out[0]}, nil
}

type App struct {
	ID           uuid.UUID `json:"id"`
	Platform     string    `json:"platform" enum:"ios,android"`
	BundleID     string    `json:"bundleId"`
	Name         string    `json:"name"`
	BuildCount   int64     `json:"buildCount"`
	InstallCount int64     `json:"installCount" doc:"Installs started from share links"`
	LatestBuild  *Build    `json:"latestBuild,omitempty"`
}

type buildOutput struct{ Body Build }
type appOutput struct{ Body App }

func (a *API) appRoutes(h huma.API) {
	register(h, op{"list-apps", http.MethodGet, "/apps", "List apps", auth.Viewer, 0}, a.listApps)
	register(h, op{"get-app", http.MethodGet, "/apps/{id}", "Get an app", auth.Viewer, 0}, a.getApp)
	register(h, op{"delete-app", http.MethodDelete, "/apps/{id}", "Delete an app with all its builds and links", auth.Admin, 0}, a.deleteApp)
	register(h, op{"list-builds", http.MethodGet, "/apps/{id}/builds", "List an app's builds, newest first", auth.Viewer, 0}, a.listBuilds)
	register(h, op{"list-unfinished-builds", http.MethodGet, "/unfinished-builds", "List builds that are processing or failed", auth.Viewer, 0}, a.unfinishedBuilds)
	register(h, op{"get-build", http.MethodGet, "/builds/{id}", "Get a build", auth.Viewer, 0}, a.getBuild)
	register(h, op{"update-build", http.MethodPatch, "/builds/{id}", "Change a build's notes", auth.Developer, 0}, a.updateBuild)
	register(h, op{"delete-build", http.MethodDelete, "/builds/{id}", "Delete a build and the links made only for it", auth.Developer, 0}, a.deleteBuild)
}

func (a *API) apps(ctx context.Context) ([]App, error) {
	org := callerFrom(ctx).OrgID
	rows, err := a.Store.ListApps(ctx, org)
	if err != nil {
		return nil, err
	}
	latest, err := a.Store.LatestBuilds(ctx, org)
	if err != nil {
		return nil, err
	}
	byApp := make(map[uuid.UUID]Build, len(latest))
	counted, err := a.withCounts(ctx, latest...)
	if err != nil {
		return nil, err
	}
	for _, b := range counted {
		byApp[*b.AppID] = b
	}
	apps := make([]App, len(rows))
	for i, r := range rows {
		apps[i] = App{ID: r.App.ID, Platform: r.App.Platform, BundleID: r.App.BundleID, Name: r.App.Name,
			BuildCount: r.BuildCount, InstallCount: r.InstallCount}
		if b, ok := byApp[r.App.ID]; ok {
			apps[i].LatestBuild = &b
		}
	}
	slices.SortFunc(apps, func(x, y App) int { // most recently updated first
		at := func(a App) time.Time {
			if a.LatestBuild == nil {
				return time.Time{}
			}
			return a.LatestBuild.CreatedAt
		}
		return at(y).Compare(at(x))
	})
	return apps, nil
}

func (a *API) listApps(ctx context.Context, _ *struct{}) (*struct{ Body []App }, error) {
	apps, err := a.apps(ctx)
	if err != nil {
		return nil, a.fail("listing apps", err)
	}
	return &struct{ Body []App }{apps}, nil
}

func (a *API) getApp(ctx context.Context, in *idInput) (*appOutput, error) {
	apps, err := a.apps(ctx)
	if err != nil {
		return nil, a.fail("loading app", err)
	}
	for _, app := range apps {
		if app.ID == in.ID {
			return &appOutput{app}, nil
		}
	}
	return nil, huma.Error404NotFound("Not found. It may have been deleted.")
}

func (a *API) deleteApp(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := a.Builds.DeleteApp(ctx, callerFrom(ctx).OrgID, in.ID); err != nil {
		return nil, a.fail("deleting app", err)
	}
	return nil, nil
}

type listBuildsInput struct {
	ID     uuid.UUID `path:"id"`
	Before string    `query:"before" format:"uuid" doc:"The nextBefore value of the previous page"`
}

type listBuildsOutput struct {
	Body struct {
		Builds     []Build    `json:"builds"`
		NextBefore *uuid.UUID `json:"nextBefore,omitempty" doc:"Set when there are more builds"`
	}
}

func (a *API) listBuilds(ctx context.Context, in *listBuildsInput) (*listBuildsOutput, error) {
	const pageSize = 30
	org := callerFrom(ctx).OrgID
	if _, err := a.Store.GetApp(ctx, store.GetAppParams{OrgID: org, ID: in.ID}); err != nil {
		return nil, a.fail("loading app", err)
	}
	p := store.ListBuildsParams{OrgID: org, AppID: &in.ID, MaxRows: pageSize + 1}
	if in.Before != "" {
		id, err := uuid.Parse(in.Before)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("before must be a build ID.")
		}
		p.Before = &id
	}
	rows, err := a.Store.ListBuilds(ctx, p)
	if err != nil {
		return nil, a.fail("listing builds", err)
	}
	out := &listBuildsOutput{}
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		out.Body.NextBefore = &rows[pageSize-1].ID
	}
	if out.Body.Builds, err = a.withCounts(ctx, rows...); err != nil {
		return nil, a.fail("counting installs", err)
	}
	return out, nil
}

func (a *API) unfinishedBuilds(ctx context.Context, _ *struct{}) (*struct{ Body []Build }, error) {
	rows, err := a.Store.UnfinishedBuilds(ctx, callerFrom(ctx).OrgID)
	if err != nil {
		return nil, a.fail("listing builds", err)
	}
	out := &struct{ Body []Build }{[]Build{}}
	for _, b := range rows {
		out.Body = append(out.Body, toBuild(b))
	}
	return out, nil
}

func (a *API) getBuild(ctx context.Context, in *idInput) (*buildOutput, error) {
	b, err := a.Store.GetBuild(ctx, store.GetBuildParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID})
	if err != nil {
		return nil, a.fail("loading build", err)
	}
	return a.oneBuild(ctx, b)
}

type updateBuildInput struct {
	ID   uuid.UUID `path:"id"`
	Body struct {
		Notes string `json:"notes" maxLength:"10000" doc:"What changed, shown to testers"`
	}
}

func (a *API) updateBuild(ctx context.Context, in *updateBuildInput) (*buildOutput, error) {
	b, err := a.Store.UpdateBuildNotes(ctx, store.UpdateBuildNotesParams{OrgID: callerFrom(ctx).OrgID, ID: in.ID, Notes: in.Body.Notes})
	if err != nil {
		return nil, a.fail("updating build", err)
	}
	return a.oneBuild(ctx, b)
}

func (a *API) deleteBuild(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := a.Builds.DeleteBuild(ctx, callerFrom(ctx).OrgID, in.ID); err != nil {
		return nil, a.fail("deleting build", err)
	}
	return nil, nil
}

func (a *API) buildFromPath(r *http.Request) (store.Build, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return store.Build{}, huma.Error404NotFound("Not found. It may have been deleted.")
	}
	return a.Store.GetBuild(r.Context(), store.GetBuildParams{OrgID: callerFrom(r.Context()).OrgID, ID: id})
}

func (a *API) buildIcon(w http.ResponseWriter, r *http.Request) {
	b, err := a.buildFromPath(r)
	if err == nil && b.IconKey == "" {
		err = huma.Error404NotFound("This build has no icon.")
	}
	var rc io.ReadCloser
	if err == nil {
		rc, err = a.Files.Get(r.Context(), b.IconKey)
	}
	if err != nil {
		writeError(w, a.fail("loading icon", err))
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400") // a build's icon never changes
	io.Copy(w, rc)
}

func (a *API) buildDownload(w http.ResponseWriter, r *http.Request) {
	b, err := a.buildFromPath(r)
	if err != nil {
		writeError(w, a.fail("loading build", err))
		return
	}
	if b.Status != "ready" {
		writeError(w, huma.Error409Conflict("This build isn't ready."))
		return
	}
	d := storage.Download{Filename: install.FileName(b, "apk"), ContentType: "application/vnd.android.package-archive", TTL: 15 * time.Minute}
	if b.Signing != "" { // only iOS builds have a signing type
		d.Filename, d.ContentType = install.FileName(b, "ipa"), "application/octet-stream"
	}
	u, err := a.Files.DownloadURL(r.Context(), b.StorageKey, d)
	if err != nil {
		writeError(w, a.fail("creating download", err))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}
