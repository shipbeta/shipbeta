package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

type endpoint struct {
	method, path string
	role         auth.Role
}

func (ep endpoint) at(id uuid.UUID) string {
	return strings.NewReplacer("{id}", id.String(), "{testerId}", id.String()).Replace(ep.path)
}

// privateEndpoints reads the API description, so new endpoints are always tested.
func privateEndpoints(t *testing.T) []endpoint {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]struct{ Description string }
	}
	if err := json.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	eps := []endpoint{ // these stream and aren't in the description
		{"PUT", "/api/v1/builds", auth.Developer},
		{"GET", "/api/v1/builds/{id}/icon.png", auth.Viewer},
		{"GET", "/api/v1/builds/{id}/download", auth.Viewer},
	}
	public := 0
	for path, methods := range doc.Paths {
		for method, o := range methods {
			if o.Description == "" {
				public++
				continue
			}
			role := strings.TrimSuffix(strings.TrimPrefix(o.Description, "Needs at least the "), " role.")
			eps = append(eps, endpoint{strings.ToUpper(method), path, auth.Role(role)})
		}
	}
	if public != 8 { // see who is signed in, set up, sign in, sign out, see an invite, join, and two for forgotten passwords
		t.Fatalf("%d endpoints are public, want 8", public)
	}
	return eps
}

type browser struct {
	*env
	client *http.Client
}

func (e *env) browser() browser {
	jar, _ := cookiejar.New(nil)
	return browser{e, &http.Client{Transport: e.srv.Client().Transport, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (b browser) send(method, path string, in any, header http.Header) (int, []byte) {
	b.Helper()
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req, _ := http.NewRequest(method, b.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	return res.StatusCode, buf.Bytes()
}

func (b browser) want(status int, method, path string, in, out any) {
	b.Helper()
	got, body := b.send(method, path, in, nil)
	if got != status {
		b.Fatalf("%s %s = %d, want %d: %s", method, path, got, status, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			b.Fatal(err)
		}
	}
}

var owner = map[string]any{"code": token, "organization": "Acme", "name": "Ada", "email": "Ada@example.com", "password": "a long password"}

func with(m map[string]any, k string, v any) map[string]any {
	out := map[string]any{k: v}
	for key, val := range m {
		if key != k {
			out[key] = val
		}
	}
	return out
}

// member adds a user with a role, creating an organization if org is uuid.Nil.
func (e *env) member(org uuid.UUID, role auth.Role) (browser, uuid.UUID) {
	e.Helper()
	ctx, st := e.Context(), e.app.store
	if org == uuid.Nil {
		o, err := st.CreateOrganization(ctx, store.CreateOrganizationParams{ID: store.NewID(), Name: "Other"})
		if err != nil {
			e.Fatal(err)
		}
		org = o.ID
	}
	email := uuid.NewString() + "@example.com"
	u, err := st.CreateUser(ctx, store.CreateUserParams{ID: store.NewID(), Email: email, Name: "x", PasswordHash: auth.HashPassword("a long password")})
	if err == nil {
		err = st.CreateMembership(ctx, store.CreateMembershipParams{OrgID: org, UserID: u.ID, Role: string(role)})
	}
	if err != nil {
		e.Fatal(err)
	}
	b := e.browser()
	b.want(200, "POST", "/api/v1/session", map[string]any{"email": email, "password": "a long password"}, nil)
	return b, org
}

func TestSetupSignInAndOut(t *testing.T) {
	e := start(t)
	b := e.browser()
	var s api.Session
	b.want(200, "GET", "/api/v1/session", nil, &s)
	if !s.SetupNeeded || s.User != nil || !s.SupportsIOS {
		t.Fatalf("session = %+v", s)
	}
	b.want(403, "POST", "/api/v1/setup", with(owner, "code", "wrong"), nil)
	b.want(422, "POST", "/api/v1/setup", with(owner, "password", "short"), nil)
	b.want(201, "POST", "/api/v1/setup", owner, &s)
	if s.User == nil || s.User.Email != "Ada@example.com" || s.Organization != "Acme" || s.Role != "owner" {
		t.Fatalf("session = %+v", s)
	}
	b.want(409, "POST", "/api/v1/setup", with(owner, "email", "eve@example.com"), nil)

	u, _ := url.Parse(e.srv.URL)
	if c := b.client.Jar.Cookies(u); len(c) != 2 || c[0].Name != "__Host-shipbeta" || c[1].Name != "__Host-shipbeta-known" {
		t.Fatalf("cookies = %v", c)
	}
	b.want(200, "GET", "/api/v1/apps", nil, nil)
	stolen := b.client.Jar.Cookies(u)[0]
	b.want(204, "DELETE", "/api/v1/session", nil, nil)
	b.want(401, "GET", "/api/v1/apps", nil, nil)
	if st, _ := e.browser().send("GET", "/api/v1/apps", nil, http.Header{"Cookie": {stolen.String()}}); st != 401 {
		t.Errorf("a signed-out cookie still works: %d", st)
	}
	b.want(401, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "nope"}, nil)
	b.want(401, "POST", "/api/v1/session", map[string]any{"email": "nobody@example.com", "password": "nope"}, nil)
	b.want(200, "POST", "/api/v1/session", map[string]any{"email": " ADA@example.com ", "password": "a long password"}, &s)

	// Changing the password signs out everywhere else.
	other := e.browser()
	other.want(200, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a long password"}, nil)
	b.want(422, "PUT", "/api/v1/me/password", map[string]any{"current": "nope", "new": "another password"}, nil)
	b.want(204, "PUT", "/api/v1/me/password", map[string]any{"current": "a long password", "new": "another password"}, nil)
	b.want(200, "GET", "/api/v1/apps", nil, nil)
	other.want(401, "GET", "/api/v1/apps", nil, nil)
	other.want(401, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a long password"}, nil)
}

func TestSetupHappensOnce(t *testing.T) {
	e := start(t)
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Go(func() {
			codes[i], _ = e.browser().send("POST", "/api/v1/setup", with(owner, "email", uuid.NewString()+"@example.com"), nil)
		})
	}
	wg.Wait()
	created := 0
	for _, c := range codes {
		if c == 201 {
			created++
		} else if c != 409 {
			t.Errorf("status %d", c)
		}
	}
	if created != 1 {
		t.Errorf("%d owners were created", created)
	}
}

func TestPasswordGuessingIsLimited(t *testing.T) {
	e := start(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	b := e.browser()
	for range 10 {
		b.want(401, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "nope"}, nil)
	}
	b.want(429, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a long password"}, nil)
}

func TestOtherWebsitesCannotActForYou(t *testing.T) {
	e := start(t)
	b, _ := e.member(uuid.Nil, auth.Owner)
	evil := http.Header{"Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"}}
	if st, _ := b.send("DELETE", "/api/v1/session", nil, evil); st != 403 {
		t.Errorf("cross-site request = %d", st)
	}
	b.want(200, "GET", "/api/v1/apps", nil, nil)
}

// objects creates one of everything in the default organization.
func (e *env) objects() (app, build, link, upload uuid.UUID) {
	e.Helper()
	b := e.upload(testfiles.Read(e.T, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": b.ID})
	var up struct{ ID uuid.UUID }
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "a", "sizeBytes": 10}, 201, &up)
	return *b.AppID, b.ID, uuid.MustParse(l.ID), up.ID
}

// bodyFor returns a valid request, so only permissions can make it fail.
func bodyFor(ep endpoint, build uuid.UUID) any {
	switch ep.method + " " + ep.path {
	case "POST /api/v1/uploads":
		return map[string]any{"fileName": "a", "sizeBytes": 10}
	case "POST /api/v1/uploads/{id}/complete":
		return map[string]any{"parts": []map[string]any{{"number": 1, "etag": "x"}}}
	case "POST /api/v1/links":
		return map[string]any{"buildId": build}
	case "PUT /api/v1/links/{id}":
		return map[string]any{"name": "taken over"}
	case "PATCH /api/v1/builds/{id}":
		return map[string]any{"notes": "taken over"}
	case "POST /api/v1/groups", "PUT /api/v1/groups/{id}", "PUT /api/v1/devices/{id}":
		return map[string]any{"name": "Taken over"}
	case "POST /api/v1/groups/{id}/testers":
		return map[string]any{"emails": []string{"eve@example.com"}}
	case "POST /api/v1/device-export":
		return map[string]any{}
	case "PUT /api/v1/organization":
		return map[string]any{"name": "Taken over"}
	case "PUT /api/v1/members/{id}":
		return map[string]any{"role": "viewer"}
	case "POST /api/v1/invites":
		return map[string]any{"label": "x", "role": "viewer"}
	case "POST /api/v1/tokens":
		return map[string]any{"name": "x", "role": "viewer"}
	case "PUT /api/v1/me/password":
		return map[string]any{"current": "a long password", "new": "a long password"}
	}
	return nil
}

func TestOrganizationsAreSeparate(t *testing.T) {
	e := start(t)
	app, build, link, upload := e.objects()
	e.member(e.org(), auth.Owner)
	var invite api.Invite
	var tok api.Token
	e.api("POST", "/api/v1/invites", map[string]any{"label": "x", "role": "viewer"}, 201, &invite)
	e.api("POST", "/api/v1/tokens", map[string]any{"name": "x", "role": "viewer"}, 201, &tok)
	victim, _ := e.member(e.org(), auth.Developer)
	group := e.group("QA", "ben@example.com")
	device, err := e.app.store.UpsertDevice(t.Context(), store.UpsertDeviceParams{ID: store.NewID(), OrgID: e.org(), Udid: "X", Name: "Ben", Product: "iPhone18,3"})
	if err != nil {
		t.Fatal(err)
	}
	intruder, _ := e.member(uuid.Nil, auth.Owner)
	for _, ep := range privateEndpoints(t) {
		takesID := strings.Contains(ep.path, "{id}")
		if !takesID && ep.path != "/api/v1/links" {
			continue
		}
		for _, id := range []uuid.UUID{app, build, link, upload, invite.ID, tok.ID, victim.id(), group.ID, group.Testers[0].ID, device.ID} {
			if st, body := intruder.send(ep.method, ep.at(id), bodyFor(ep, build), nil); st != 404 {
				t.Errorf("%s %s = %d, want 404: %s", ep.method, ep.at(id), st, body)
			}
		}
	}
	for _, path := range []string{"/api/v1/apps", "/api/v1/unfinished-builds", "/api/v1/groups", "/api/v1/devices"} {
		if _, body := intruder.send("GET", path, nil, nil); strings.TrimSpace(string(body)) != "[]" {
			t.Errorf("%s shows another organization's data: %s", path, body)
		}
	}
	var members []api.Member
	intruder.want(200, "GET", "/api/v1/members", nil, &members)
	if len(members) != 1 {
		t.Errorf("sees %d members, want only themselves", len(members))
	}
	// Nothing was changed along the way.
	victim.want(200, "GET", "/api/v1/apps", nil, nil)
	if res, _ := e.do("GET", "/api/v1/apps", tok.Secret, nil); res.StatusCode != 200 {
		t.Error("the token was deleted")
	}
	victim.want(200, "POST", "/api/v1/join/look", map[string]any{"token": inviteToken(invite)}, nil)
	e.api("DELETE", "/api/v1/uploads/"+upload.String(), nil, 204, nil)
	var b api.Build
	e.api("GET", "/api/v1/builds/"+build.String(), nil, 200, &b)
	var links []api.Link
	e.api("GET", "/api/v1/apps/"+app.String()+"/links", nil, 200, &links)
	if b.Notes != "" || len(links) != 1 || links[0].Status != "active" || links[0].Name != "" {
		t.Errorf("build = %+v, links = %+v", b, links)
	}
}

func TestRolesLimitEveryEndpoint(t *testing.T) {
	e := start(t)
	org, err := e.app.store.DefaultOrganization(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []auth.Role{auth.Viewer, auth.Developer, auth.Admin} {
		b, _ := e.member(org.ID, role)
		for _, ep := range privateEndpoints(t) {
			if ep.path == "/api/v1/me/membership" {
				continue // would end the session; tested on its own
			}
			st, body := b.send(ep.method, ep.at(uuid.New()), bodyFor(ep, uuid.New()), nil)
			if refused := st == 403; refused == role.Allows(ep.role) {
				t.Errorf("%s: %s %s = %d (needs %s): %s", role, ep.method, ep.path, st, ep.role, body)
			}
		}
	}
}

func (b browser) form(link, password string) (int, string) {
	b.Helper()
	res, err := b.client.PostForm(link, url.Values{"password": {password}})
	if err != nil {
		b.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	return res.StatusCode, buf.String()
}

func (b browser) page(link string) (int, string) {
	b.Helper()
	st, body := b.send("GET", strings.TrimPrefix(link, b.srv.URL), nil, nil)
	return st, string(body)
}

func TestLinkPassword(t *testing.T) {
	e := start(t)
	build := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	e.api("POST", "/api/v1/links", map[string]any{"buildId": build.ID, "password": "7 chars"}, 422, nil)
	l := e.link(map[string]any{"buildId": build.ID, "password": "open sesame"})
	other := e.link(map[string]any{"buildId": build.ID, "password": "open sesame"})

	b := e.browser()
	if st, p := b.page(l.URL); st != 200 || !strings.Contains(p, `name="password"`) || strings.Contains(p, "Sample App") || installHref.MatchString(p) {
		t.Fatalf("a locked page gives something away (%d):\n%s", st, p)
	}
	if st, p := b.form(l.URL, "wrong"); st != 403 || !strings.Contains(p, "isn&#39;t right") {
		t.Errorf("wrong password = %d", st)
	}
	if st, _ := b.form(l.URL, "open sesame"); st != 303 {
		t.Fatalf("right password = %d", st)
	}
	_, p := b.page(l.URL)
	target := e.installURL([]byte(p))
	if _, p := b.page(other.URL); installHref.MatchString(p) {
		t.Error("unlocking one link unlocked another")
	}
	if res, _ := e.do("GET", target, "", nil); res.StatusCode != 200 { // phones download without cookies
		t.Errorf("download = %d", res.StatusCode)
	}

	// Editing other rules keeps the password; changing it locks everyone out again.
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"name": "QA"}, 200, nil)
	if _, p := b.page(l.URL); !installHref.MatchString(p) {
		t.Error("an unrelated change locked the link")
	}
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"password": "new password"}, 200, nil)
	if _, p := b.page(l.URL); installHref.MatchString(p) {
		t.Error("the old password still works")
	}
	if res, _ := e.do("GET", target, "", nil); res.StatusCode != 404 {
		t.Errorf("an old download still works: %d", res.StatusCode)
	}
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"password": ""}, 200, nil)
	if _, p := e.browser().page(l.URL); !installHref.MatchString(p) {
		t.Error("removing the password didn't open the link")
	}
	for range 10 {
		b.form(other.URL, "wrong")
	}
	if st, _ := b.form(other.URL, "open sesame"); st != 429 {
		t.Errorf("guessing is not limited: %d", st)
	}
}

func TestInstallLimit(t *testing.T) {
	e := start(t)
	build := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": build.ID, "installLimit": 2})
	var targets []string
	for range 5 {
		_, page := e.do("GET", l.URL, "", nil)
		targets = append(targets, e.installURL(page))
	}
	// Five phones tap at once, and each asks twice.
	var wg sync.WaitGroup
	ok := make([]bool, len(targets))
	for i, u := range targets {
		wg.Go(func() {
			a, _ := e.do("GET", u, "", nil)
			b, _ := e.do("GET", u, "", nil)
			if ok[i] = a.StatusCode == 200; ok[i] != (b.StatusCode == 200) {
				t.Errorf("a retry got a different answer: %d then %d", a.StatusCode, b.StatusCode)
			}
		})
	}
	wg.Wait()
	allowed := 0
	for _, v := range ok {
		if v {
			allowed++
		}
	}
	if allowed != 2 {
		t.Errorf("%d installs were allowed, want 2", allowed)
	}
	if res, _ := e.do("GET", l.URL, "", nil); res.StatusCode != 404 {
		t.Errorf("the page still works at its limit: %d", res.StatusCode)
	}
	var links []api.Link
	e.api("GET", "/api/v1/apps/"+build.AppID.String()+"/links", nil, 200, &links)
	if links[0].InstallCount != 2 || links[0].Status != "limit_reached" {
		t.Errorf("link = %+v", links[0])
	}
	var apps []api.App
	e.api("GET", "/api/v1/apps", nil, 200, &apps)
	if apps[0].InstallCount != 2 || apps[0].BuildCount != 1 {
		t.Errorf("app = %+v", apps[0])
	}
}

func TestLinkExpiry(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "expiresAt": time.Now().Add(-time.Hour)}, 422, nil)
	l := e.link(map[string]any{"buildId": b.ID, "expiresAt": time.Now().Add(1500 * time.Millisecond)})
	if res, _ := e.do("GET", l.URL, "", nil); res.StatusCode != 200 {
		t.Errorf("before expiry = %d", res.StatusCode)
	}
	time.Sleep(1600 * time.Millisecond)
	if res, _ := e.do("GET", l.URL, "", nil); res.StatusCode != 404 {
		t.Errorf("after expiry = %d", res.StatusCode)
	}
}

func (e *env) eventually(what string, ok func() bool) {
	e.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	e.Errorf("timed out: %s", what)
}

func TestDeletingRemovesFiles(t *testing.T) {
	e := start(t)
	one, two := e.upload(testfiles.Read(t, "apk/classic-1.apk")), e.upload(testfiles.Read(t, "apk/classic-2.apk"))
	fixed := e.link(map[string]any{"buildId": two.ID})
	latest := e.link(map[string]any{"buildId": two.ID, "latest": true})
	keys := map[uuid.UUID][]string{}
	for _, b := range []api.Build{one, two} {
		row, err := e.app.store.GetBuild(t.Context(), store.GetBuildParams{OrgID: e.org(), ID: b.ID})
		if err != nil {
			t.Fatal(err)
		}
		keys[b.ID] = []string{row.StorageKey, row.IconKey}
	}
	gone := func(id uuid.UUID) func() bool {
		return func() bool {
			for _, key := range keys[id] {
				if _, err := e.app.files.Size(t.Context(), key); !errors.Is(err, storage.ErrNotFound) {
					return false
				}
			}
			return true
		}
	}

	e.api("DELETE", "/api/v1/builds/"+two.ID.String(), nil, 204, nil)
	e.eventually("the deleted build's file is removed", gone(two.ID))
	if res, _ := e.do("GET", fixed.URL, "", nil); res.StatusCode != 404 {
		t.Errorf("a link to a deleted build = %d", res.StatusCode)
	}
	if _, page := e.do("GET", latest.URL, "", nil); !strings.Contains(string(page), "Version 1.0.0") {
		t.Error("the latest link didn't fall back to the previous build")
	}
	if gone(one.ID)() {
		t.Error("the wrong file was removed")
	}
	e.api("DELETE", "/api/v1/apps/"+one.AppID.String(), nil, 204, nil)
	e.eventually("the deleted app's files are removed", gone(one.ID))
	e.api("GET", "/api/v1/apps/"+one.AppID.String(), nil, 404, nil)
	e.api("DELETE", "/api/v1/apps/"+one.AppID.String(), nil, 404, nil)
}

func (e *env) org() uuid.UUID {
	o, err := e.app.store.DefaultOrganization(e.Context())
	if err != nil {
		e.Fatal(err)
	}
	return o.ID
}

func TestCleanupOnStart(t *testing.T) {
	e := start(t)
	failed := e.upload([]byte("not an app"))
	kept := e.upload([]byte("not an app either"))
	var up struct{ ID uuid.UUID }
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "a", "sizeBytes": 10}, 201, &up)
	db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	db.Exec(t.Context(), "UPDATE builds SET created_at = now() - interval '8 days' WHERE id = $1", failed.ID)
	db.Exec(t.Context(), "UPDATE uploads SET expires_at = now() - interval '2 hours' WHERE id = $1", up.ID)
	e.restart()
	e.eventually("the old failed build is removed", func() bool {
		var list []api.Build
		e.api("GET", "/api/v1/unfinished-builds", nil, 200, &list)
		return len(list) == 1 && list[0].ID == kept.ID
	})
	e.eventually("the abandoned upload is closed", func() bool {
		var status string
		db.QueryRow(t.Context(), "SELECT status FROM uploads WHERE id = $1", up.ID).Scan(&status)
		return status == "aborted"
	})
}

func TestDashboardDoesNotHideAPIErrors(t *testing.T) {
	e := start(t)
	res, body := e.do("GET", "/api/v1/nothing-here", token, nil)
	if res.StatusCode != 404 || !json.Valid(body) {
		t.Errorf("unknown API address = %d %s", res.StatusCode, body)
	}
}
