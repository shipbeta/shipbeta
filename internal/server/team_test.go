package server

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func (b browser) session() (s api.Session) {
	b.Helper()
	b.want(200, "GET", "/api/v1/session", nil, &s)
	return s
}

func (b browser) id() uuid.UUID { b.Helper(); return b.session().User.ID }

func inviteToken(i api.Invite) string { _, t, _ := strings.Cut(i.URL, "#"); return t }

func (b browser) invite(role string) string {
	b.Helper()
	var i api.Invite
	b.want(201, "POST", "/api/v1/invites", map[string]any{"label": "Ben", "role": role}, &i)
	if !strings.HasPrefix(i.URL, b.srv.URL+"/join#") {
		b.Fatalf("invite link = %s", i.URL)
	}
	return inviteToken(i)
}

func joining(token, email, password string) map[string]any {
	return map[string]any{"token": token, "name": "Ben", "email": email, "password": password}
}

func TestInviteAndJoin(t *testing.T) {
	e := start(t)
	ada := e.browser()
	ada.want(201, "POST", "/api/v1/setup", owner, nil)
	token := ada.invite("developer")

	var invites []api.Invite
	ada.want(200, "GET", "/api/v1/invites", nil, &invites)
	if len(invites) != 1 || invites[0].URL != "" {
		t.Errorf("open invites must not show their links again: %+v", invites)
	}

	ben := e.browser()
	var look struct{ Organization, Role string }
	ben.want(200, "POST", "/api/v1/join/look", map[string]any{"token": token}, &look)
	if look.Organization != "Acme" || look.Role != "developer" {
		t.Errorf("invite = %+v", look)
	}
	ben.want(404, "POST", "/api/v1/join/look", map[string]any{"token": "nope"}, nil)
	ben.want(422, "POST", "/api/v1/join", joining(token, "ben@example.com", "short"), nil)
	ben.want(201, "POST", "/api/v1/join", joining(token, "ben@example.com", "bens password"), nil)
	if s := ben.session(); s.Role != "developer" || s.Organization != "Acme" || s.User.Name != "Ben" {
		t.Errorf("session = %+v", s)
	}
	e.browser().want(404, "POST", "/api/v1/join", joining(token, "eve@example.com", "eves password"), nil)

	// Existing accounts need their own password, and can't join twice.
	again := ada.invite("admin")
	e.browser().want(422, "POST", "/api/v1/join", joining(again, "BEN@example.com", "a guessed password"), nil)
	e.browser().want(409, "POST", "/api/v1/join", joining(again, "ben@example.com", "bens password"), nil)
	if ben.session().Role != "developer" {
		t.Error("a member raised their own role with an invite")
	}

	// Someone who was removed can come back with a new invite.
	ada.want(204, "DELETE", "/api/v1/members/"+ben.id().String(), nil, nil)
	ben.want(401, "GET", "/api/v1/apps", nil, nil)
	ben.want(403, "POST", "/api/v1/session", map[string]any{"email": "ben@example.com", "password": "bens password"}, nil)
	ben.want(201, "POST", "/api/v1/join", joining(again, "ben@example.com", "bens password"), nil)
	if ben.session().Role != "admin" {
		t.Error("rejoining didn't use the new invite's role")
	}

	withdrawn := ada.invite("viewer")
	ada.want(200, "GET", "/api/v1/invites", nil, &invites)
	ada.want(204, "DELETE", "/api/v1/invites/"+invites[0].ID.String(), nil, nil)
	e.browser().want(404, "POST", "/api/v1/join", joining(withdrawn, "eve@example.com", "eves password"), nil)
}

func TestInviteWorksOnceAndExpires(t *testing.T) {
	e := start(t)
	ada, _ := e.member(e.org(), auth.Owner)
	token := ada.invite("viewer")
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Go(func() {
			codes[i], _ = e.browser().send("POST", "/api/v1/join", joining(token, uuid.NewString()+"@example.com", "long password"), nil)
		})
	}
	wg.Wait()
	joined := 0
	for _, c := range codes {
		if c == 201 {
			joined++
		} else if c != 404 {
			t.Errorf("status %d", c)
		}
	}
	if joined != 1 {
		t.Errorf("%d people used one invite", joined)
	}
	late := ada.invite("viewer")
	e.sql("UPDATE invites SET expires_at = now() - interval '1 second'")
	e.browser().want(404, "POST", "/api/v1/join", joining(late, "late@example.com", "long password"), nil)
}

func (e *env) sql(q string, args ...any) {
	e.Helper()
	db, err := pgx.Connect(e.Context(), e.cfg.DatabaseURL)
	if err != nil {
		e.Fatal(err)
	}
	defer db.Close(e.Context())
	if _, err := db.Exec(e.Context(), q, args...); err != nil {
		e.Fatal(err)
	}
}

func TestOwnersAreProtected(t *testing.T) {
	e := start(t)
	ada, org := e.member(e.org(), auth.Owner)
	bea, _ := e.member(org, auth.Admin)
	dev, _ := e.member(org, auth.Developer)
	path := func(b browser) string { return "/api/v1/members/" + b.id().String() }
	role := func(r string) map[string]any { return map[string]any{"role": r} }

	bea.want(403, "PUT", path(ada), role("viewer"), nil)
	bea.want(403, "DELETE", path(ada), nil, nil)
	bea.want(403, "PUT", path(bea), role("owner"), nil)
	bea.want(403, "PUT", path(dev), role("owner"), nil)
	e.api("PUT", path(dev), role("owner"), 403, nil) // the server's admin token isn't an owner either
	bea.want(422, "POST", "/api/v1/invites", map[string]any{"label": "x", "role": "owner"}, nil)

	// The last owner has to stay.
	ada.want(409, "PUT", path(ada), role("admin"), nil)
	ada.want(409, "DELETE", path(ada), nil, nil)
	ada.want(409, "DELETE", "/api/v1/me/membership", nil, nil)

	// A new role applies right away, without signing in again.
	bea.want(204, "PUT", path(dev), role("viewer"), nil)
	dev.want(403, "POST", "/api/v1/uploads", map[string]any{"fileName": "a", "sizeBytes": 1}, nil)
	dev.want(204, "DELETE", "/api/v1/me/membership", nil, nil)
	dev.want(401, "GET", "/api/v1/apps", nil, nil)

	ada.want(204, "PUT", path(bea), role("owner"), nil)
	ada.want(204, "PUT", path(ada), role("admin"), nil)
	ada.want(403, "PUT", path(bea), role("viewer"), nil)
}

func TestTwoOwnersCannotBothLeave(t *testing.T) {
	e := start(t)
	for range 5 {
		a, org := e.member(uuid.Nil, auth.Owner)
		b, _ := e.member(org, auth.Owner)
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, who := range []browser{a, b} {
			wg.Go(func() { codes[i], _ = who.send("DELETE", "/api/v1/me/membership", nil, nil) })
		}
		wg.Wait()
		if codes[0]+codes[1] != 204+409 {
			t.Fatalf("statuses = %v, want one 204 and one 409", codes)
		}
	}
}

func TestAPITokens(t *testing.T) {
	e := start(t)
	ada, _ := e.member(e.org(), auth.Owner)
	create := func(in map[string]any) (tok api.Token) {
		t.Helper()
		ada.want(201, "POST", "/api/v1/tokens", in, &tok)
		if !strings.HasPrefix(tok.Secret, "shipbeta_") {
			t.Fatalf("token = %+v", tok)
		}
		return tok
	}
	ci := create(map[string]any{"name": "CI", "role": "developer"})
	reader := create(map[string]any{"name": "Status page", "role": "viewer"})
	ada.want(422, "POST", "/api/v1/tokens", map[string]any{"name": "x", "role": "admin"}, nil)
	ada.want(422, "POST", "/api/v1/tokens", map[string]any{"name": "x", "role": "viewer", "expiresAt": time.Now().Add(-time.Hour)}, nil)

	apk := testfiles.Read(t, "apk/classic-1.apk")
	if res, body := e.do("PUT", "/api/v1/builds?fileName=a.apk", ci.Secret, apk); res.StatusCode != 201 {
		t.Errorf("upload with a developer token = %d: %s", res.StatusCode, body)
	}
	if res, _ := e.do("PUT", "/api/v1/builds?fileName=a.apk", reader.Secret, apk); res.StatusCode != 403 {
		t.Errorf("upload with a viewer token = %d", res.StatusCode)
	}
	// Even a developer token can't reach people, tokens or accounts.
	for _, ep := range privateEndpoints(t) {
		if ep.role == auth.Admin || strings.Contains(ep.path, "/me/") {
			body, _ := jsonBody(bodyFor(ep, uuid.New()))
			if res, _ := e.do(ep.method, ep.at(uuid.New()), ci.Secret, body); res.StatusCode != 403 {
				t.Errorf("%s %s with an API token = %d, want 403", ep.method, ep.path, res.StatusCode)
			}
		}
	}

	var list []api.Token
	ada.want(200, "GET", "/api/v1/tokens", nil, &list)
	if len(list) != 2 || list[0].Secret != "" || list[1].Secret != "" || list[1].LastUsedAt == nil || list[1].CreatedBy != "x" {
		t.Errorf("tokens = %+v", list)
	}
	ada.want(204, "DELETE", "/api/v1/tokens/"+ci.ID.String(), nil, nil)
	if res, _ := e.do("GET", "/api/v1/apps", ci.Secret, nil); res.StatusCode != 401 {
		t.Errorf("a deleted token = %d", res.StatusCode)
	}
	brief := create(map[string]any{"name": "Short", "role": "viewer", "expiresAt": time.Now().Add(time.Second)})
	if res, _ := e.do("GET", "/api/v1/apps", brief.Secret, nil); res.StatusCode != 200 {
		t.Errorf("before expiry = %d", res.StatusCode)
	}
	time.Sleep(1100 * time.Millisecond)
	if res, _ := e.do("GET", "/api/v1/apps", brief.Secret, nil); res.StatusCode != 401 {
		t.Errorf("after expiry = %d", res.StatusCode)
	}
}

func TestResetPasswordCommand(t *testing.T) {
	e := start(t)
	ada := e.browser()
	ada.want(201, "POST", "/api/v1/setup", owner, nil)
	if _, err := ResetPassword(t.Context(), e.cfg, "nobody@example.com"); err == nil {
		t.Error("reset an account that doesn't exist")
	}
	password, err := ResetPassword(t.Context(), e.cfg, "ADA@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ada.want(401, "GET", "/api/v1/apps", nil, nil)
	ada.want(401, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a long password"}, nil)
	ada.want(200, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": password}, nil)
}

func TestInvitesEndWithTheirCreatorsAccess(t *testing.T) {
	e := start(t)
	ada, org := e.member(e.org(), auth.Owner)
	open := func(token string) int {
		st, _ := e.browser().send("POST", "/api/v1/join/look", map[string]any{"token": token}, nil)
		return st
	}
	kept := ada.invite("viewer")

	removed, _ := e.member(org, auth.Admin)
	link := removed.invite("admin")
	ada.want(204, "DELETE", "/api/v1/members/"+removed.id().String(), nil, nil)
	if st := open(link); st != 404 {
		t.Errorf("an invite from a removed admin = %d", st)
	}
	demoted, _ := e.member(org, auth.Admin)
	link = demoted.invite("admin")
	ada.want(204, "PUT", "/api/v1/members/"+demoted.id().String(), map[string]any{"role": "developer"}, nil)
	if st := open(link); st != 404 {
		t.Errorf("an invite from a demoted admin = %d", st)
	}
	leaving, _ := e.member(org, auth.Admin)
	link = leaving.invite("admin")
	leaving.want(204, "DELETE", "/api/v1/me/membership", nil, nil)
	if st := open(link); st != 404 {
		t.Errorf("an invite from an admin who left = %d", st)
	}
	if st := open(kept); st != 200 {
		t.Errorf("someone else's invite = %d", st)
	}
}

// While an admin is being demoted, requests they already sent must not count.
func TestDemotionBeatsRequestsInFlight(t *testing.T) {
	e := start(t)
	_, org := e.member(e.org(), auth.Owner)
	for name, req := range map[string]struct {
		method, path string
		body         any
	}{
		"raise own role": {"PUT", "/api/v1/members/{me}", map[string]any{"role": "admin"}},
		"invite":         {"POST", "/api/v1/invites", map[string]any{"label": "x", "role": "admin"}},
	} {
		bea, _ := e.member(org, auth.Admin)
		id := bea.id()
		db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tx.Exec(t.Context(), "SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE", org)
		status := make(chan int)
		go func() {
			st, _ := bea.send(req.method, strings.Replace(req.path, "{me}", id.String(), 1), req.body, nil)
			status <- st
		}()
		time.Sleep(400 * time.Millisecond) // the request passes its first check and waits
		tx.Exec(t.Context(), "UPDATE memberships SET role = 'viewer' WHERE org_id = $1 AND user_id = $2", org, id)
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := <-status; st != 403 {
			t.Errorf("%s = %d, want 403", name, st)
		}
		if role := bea.session().Role; role != "viewer" {
			t.Errorf("%s: role is now %s", name, role)
		}
		db.Close(t.Context())
	}
}

func TestSetupComesBeforeInvites(t *testing.T) {
	e := start(t)
	e.api("POST", "/api/v1/invites", map[string]any{"label": "x", "role": "admin"}, 409, nil)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	e.api("POST", "/api/v1/invites", map[string]any{"label": "x", "role": "admin"}, 201, nil)
}

func (e *env) query(dest any, q string) {
	e.Helper()
	db, err := pgx.Connect(e.Context(), e.cfg.DatabaseURL)
	if err != nil {
		e.Fatal(err)
	}
	defer db.Close(e.Context())
	if err := db.QueryRow(e.Context(), q).Scan(dest); err != nil {
		e.Fatal(err)
	}
}

func TestNoteForTesters(t *testing.T) {
	e := start(t)
	ada, _ := e.member(e.org(), auth.Owner)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": b.ID})
	ada.want(204, "PUT", "/api/v1/organization", map[string]any{"name": "Acme", "installNote": "Ask <Ada> first"}, nil)
	ada.want(204, "PUT", "/api/v1/organization", map[string]any{"name": "Acme 2"}, nil) // keeps the note
	if s := ada.session(); s.InstallNote != "Ask <Ada> first" || s.Organization != "Acme 2" || s.Version == "" {
		t.Errorf("session = %+v", s)
	}
	_, page := e.do("GET", l.URL, "", nil)
	if !strings.Contains(string(page), "Ask &lt;Ada&gt; first") || !strings.Contains(string(page), "https://github.com/shipbeta/shipbeta") {
		t.Errorf("page:\n%s", page)
	}
	if s := e.browser().session(); s.Version != "" || s.InstallNote != "" {
		t.Errorf("strangers can see %+v", s)
	}
}
