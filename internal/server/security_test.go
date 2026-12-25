package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

// from sends a request as if it came from another address, through a proxy.
func (b browser) from(ip, method, path string, in any) int {
	b.Helper()
	st, _ := b.send(method, path, in, http.Header{"X-Real-Test-Ip": {ip}})
	return st
}

func startBehindProxy(t *testing.T) *env {
	e := start(t)
	e.cfg.ClientIPHeader = "X-Real-Test-Ip"
	e.restart()
	return e
}

func signIn(password string) map[string]any {
	return map[string]any{"email": "ada@example.com", "password": password}
}

func (e *env) resetToken(n int) string {
	e.Helper()
	e.browser().want(202, "POST", "/api/v1/password-reset", map[string]any{"email": "ada@example.com"}, nil)
	_, token, _ := strings.Cut(linkIn(e.T, e.mails(n)[n-1]), "#")
	return token
}

// Someone who knows the old password must be out once it is reset, even if
// they keep trying at that very moment.
func TestResetEndsSignInsInFlight(t *testing.T) {
	e := startBehindProxy(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	token := e.resetToken(1)
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var mu sync.Mutex
	var sessions []browser
	for i := range 3 {
		wg.Go(func() {
			for n := 0; ctx.Err() == nil; n++ {
				b := e.browser()
				if b.from(fmt.Sprintf("10.%d.%d.%d", i, n/250, n%250), "POST", "/api/v1/session", signIn("a long password")) == 200 {
					mu.Lock()
					sessions = append(sessions, b)
					mu.Unlock()
				}
			}
		})
	}
	time.Sleep(300 * time.Millisecond)
	e.browser().want(204, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "a new password"}, nil)
	time.Sleep(300 * time.Millisecond)
	stop()
	wg.Wait()
	alive := 0
	for _, b := range sessions {
		if st, _ := b.send("GET", "/api/v1/apps", nil, nil); st == 200 {
			alive++
		}
	}
	if len(sessions) == 0 || alive > 0 {
		t.Errorf("%d of %d sessions with the old password survived the reset", alive, len(sessions))
	}
}

func TestOldPasswordCannotUndoAReset(t *testing.T) {
	e := start(t)
	attacker := e.browser()
	attacker.want(201, "POST", "/api/v1/setup", owner, nil)
	token := e.resetToken(1)
	// "Changing" the password must not kill the owner's emailed link.
	attacker.want(204, "PUT", "/api/v1/me/password", map[string]any{"current": "a long password", "new": "a long password"}, nil)
	e.browser().want(204, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "a new password"}, nil)
	e.browser().want(404, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "once more please"}, nil)

	// A change that was checked before the reset, but saved after it, must fail.
	again := e.browser()
	again.want(200, "POST", "/api/v1/session", signIn("a new password"), nil)
	db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	tx, _ := db.Begin(t.Context())
	tx.Exec(t.Context(), "UPDATE users SET password_hash = $1", auth.HashPassword("set by the owner"))
	done := make(chan int)
	go func() {
		st, _ := again.send("PUT", "/api/v1/me/password", map[string]any{"current": "a new password", "new": "set by the attacker"}, nil)
		done <- st
	}()
	time.Sleep(600 * time.Millisecond)
	tx.Commit(t.Context())
	if st := <-done; st == 204 {
		t.Error("an old request replaced the new password")
	}
	e.browser().want(200, "POST", "/api/v1/session", signIn("set by the owner"), nil)
}

func TestGuessingFromManyAddresses(t *testing.T) {
	e := startBehindProxy(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "password": "7 chars"}, 422, nil)
	l := e.link(map[string]any{"buildId": b.ID, "password": "open sesame"})
	guess := func(ip string) int {
		req, _ := http.NewRequest("POST", l.URL, strings.NewReader(url.Values{"password": {"nope"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Real-Test-Ip", ip)
		res, err := e.browser().client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	for i := range 10 { // one home connection has 2^64 of these
		guess(fmt.Sprintf("2001:db8:1:2::%x", i+1))
	}
	if st := guess("2001:db8:1:2:ffff::1"); st != 429 {
		t.Errorf("an 11th guess from the same IPv6 network = %d", st)
	}
	limited := false
	for i := range 110 {
		limited = limited || guess(fmt.Sprintf("10.1.%d.1", i)) == 429
	}
	if !limited {
		t.Error("guesses from many addresses are never limited")
	}
}

func TestInventedEmailsAreLimited(t *testing.T) {
	e := startBehindProxy(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	b := e.browser()
	limited := false
	for i := range 110 {
		limited = limited || b.from("10.9.9.9", "POST", "/api/v1/session", map[string]any{"email": fmt.Sprintf("x%d@example.com", i), "password": "x"}) == 429
	}
	if !limited {
		t.Error("one address can check any number of passwords")
	}
	if st := b.from("10.9.9.8", "POST", "/api/v1/session", signIn("a long password")); st != 200 {
		t.Errorf("someone else signing in = %d", st)
	}
}

func TestStrangersCannotLockYouOut(t *testing.T) {
	e := startBehindProxy(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	ada := e.browser()
	if st := ada.from("10.0.0.1", "POST", "/api/v1/session", signIn("a long password")); st != 200 {
		t.Fatal(st)
	}
	ada.want(204, "DELETE", "/api/v1/session", nil, nil)
	for i := range 110 {
		e.browser().from(fmt.Sprintf("10.2.%d.1", i), "POST", "/api/v1/session", signIn("nope"))
	}
	if st := e.browser().from("10.3.0.1", "POST", "/api/v1/session", signIn("a long password")); st != 429 {
		t.Errorf("an unknown browser during an attack = %d", st)
	}
	if st := ada.from("10.0.0.1", "POST", "/api/v1/session", signIn("a long password")); st != 200 {
		t.Errorf("a browser that signed in before = %d", st)
	}
}

func TestEmailLinksKeepTheirSecretOutOfLogs(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	e.link(map[string]any{"buildId": b.ID, "groupId": g.ID, "notify": true})
	u, err := url.Parse(linkIn(t, e.mails(1)[0]))
	if err != nil || u.RawQuery != "" || !strings.HasPrefix(u.Fragment, "t=") {
		t.Errorf("link = %v: the part after # is never sent to a server, the rest is", u)
	}
}

func TestNobodyIsEmailedTwice(t *testing.T) {
	e := start(t)
	for i := range 4 {
		b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
		g := e.group(uuid.NewString(), fmt.Sprintf("t%d@example.com", i))
		l := e.link(map[string]any{"buildId": b.ID, "latest": true, "groupId": g.ID, "notify": true})
		// The upload's own announcement can run after the link was made.
		e.sql("INSERT INTO river_job (args, kind, max_attempts, queue, state) VALUES (jsonb_build_object('orgId', $1::text, 'buildId', $2::text), 'announce_build', 5, 'email', 'available')", e.org().String(), b.ID.String())
		time.Sleep(200 * time.Millisecond)
		e.mails(i + 1)
		e.api("DELETE", "/api/v1/links/"+l.ID, nil, 204, nil)
	}
}

func TestRenamingALinkKeepsANewPassword(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": b.ID, "password": "old password"})
	db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	tx, _ := db.Begin(t.Context())
	hash := auth.HashPassword("new password")
	tx.Exec(t.Context(), "UPDATE share_links SET password_hash = $1", hash)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.do("PUT", "/api/v1/links/"+l.ID, token, []byte(`{"name":"QA"}`))
	}()
	time.Sleep(300 * time.Millisecond)
	tx.Commit(t.Context())
	<-done
	var got string
	e.query(&got, "SELECT password_hash FROM share_links")
	if got != hash {
		t.Error("renaming a link brought back its old password")
	}
}

func TestCrashFilesDoNotStopTheServer(t *testing.T) {
	e := start(t)
	files := testfiles.CrashFiles(t)
	for _, name := range []string{"deeply nested provisioning profile", "four billion strings"} { // the sandbox tests them all
		data := files[name]
		if b := e.upload(data); b.Status != "failed" || strings.Contains(b.Error, "Something went wrong") {
			t.Errorf("%s: %+v", name, b)
		}
	}
	var retries int
	e.query(&retries, "SELECT coalesce(max(attempt), 0) FROM river_job WHERE kind = 'process_build'")
	if retries != 1 {
		t.Errorf("a file that can't be read was tried %d times", retries)
	}
	if b := e.upload(testfiles.Read(t, "apk/classic-1.apk")); b.Status != "ready" {
		t.Errorf("the next build = %+v", b)
	}
}

func TestTooManyDevicesOrUploads(t *testing.T) {
	e := start(t)
	many := make([]string, 3000)
	for i := range many {
		many[i] = fmt.Sprintf("%040X", i)
	}
	if b := e.upload(ipaFor(t, "1.0", many...)); b.Status != "failed" || !strings.Contains(b.Error, "more devices") {
		t.Errorf("build = %+v", b)
	}
	e.sql(`INSERT INTO uploads (id, org_id, file_name, size_bytes, part_size, storage_key, storage_upload_id, expires_at)
		SELECT gen_random_uuid(), $1, 'x', 1, 1, 'x', 'x', now() + interval '1 hour' FROM generate_series(1, 200)`, e.org())
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "a.apk", "sizeBytes": 10}, 422, nil)
}

func TestCLIRefusesStrangeLinks(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	good := c.transport
	for _, bad := range []string{`https://x/\u001b]0;owned\u0007`, `javascript:alert(1)`, `https://x/a\nb`} {
		c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" && r.URL.Path == "/api/v1/links" {
				return &http.Response{StatusCode: 201, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(`{"id":"x","url":"` + bad + `"}`))}, nil
			}
			return good.RoundTrip(r)
		})
		code, out, _ := c.runContext(t.Context(), "upload", testfiles.Path("apk/classic-1.apk"))
		if code == 0 || out != "" {
			t.Errorf("%q was printed as a link: %q", bad, out)
		}
	}
}

func TestResetHelpsABrowserThatWasLockedOut(t *testing.T) {
	e := start(t)
	ada := e.browser()
	ada.want(201, "POST", "/api/v1/setup", owner, nil) // from here on, a known browser
	ada.want(204, "DELETE", "/api/v1/session", nil, nil)
	for range 11 {
		ada.send("POST", "/api/v1/session", signIn("nope"), nil)
	}
	ada.want(204, "PUT", "/api/v1/password-reset", map[string]any{"token": e.resetToken(1), "password": "a new password"}, nil)
	ada.want(200, "POST", "/api/v1/session", signIn("a new password"), nil)
}

func TestRightPasswordsAreNotCounted(t *testing.T) {
	e := startBehindProxy(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": b.ID, "password": "open sesame"})
	for i := range 250 { // a big team opens the link at the same time
		req, _ := http.NewRequest("POST", l.URL, strings.NewReader("password=open+sesame"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Real-Test-Ip", fmt.Sprintf("10.5.%d.1", i))
		res, err := e.browser().client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 303 {
			t.Fatalf("person %d with the right password = %d", i+1, res.StatusCode)
		}
	}
	for i := range 120 { // an office behind one address
		if st := e.browser().from("10.6.0.1", "POST", "/api/v1/session", signIn("a long password")); st != 200 {
			t.Fatalf("sign-in %d with the right password = %d", i+1, st)
		}
	}
}

func TestResetCommandEndsEmailedLinks(t *testing.T) {
	e := start(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	token := e.resetToken(1)
	if _, err := ResetPassword(t.Context(), e.cfg, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	e.browser().want(404, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "set by someone else"}, nil)
}

func TestFailedEmailsCanBeSentAgain(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	e.box.RequireSignIn("PLAIN", "x") // the mail server refuses us for now
	l := e.link(map[string]any{"buildId": b.ID, "latest": true, "groupId": g.ID, "notify": true})
	e.eventually("the email is tried", func() bool {
		var n int
		e.query(&n, "SELECT count(*) FROM river_job WHERE kind = 'email_build' AND state = 'retryable'")
		return n == 1
	})
	e.sql("UPDATE river_job SET attempt = max_attempts - 1, state = 'available', scheduled_at = now() WHERE kind = 'email_build'")
	e.eventually("the last try fails", func() bool {
		var n int
		e.query(&n, "SELECT count(*) FROM river_job WHERE kind = 'email_build' AND state = 'discarded'")
		return n == 1
	})
	e.box.RequireSignIn("", "")
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"notify": false}, 200, nil)
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"notify": true}, 200, nil)
	e.mails(1)
}

func TestStrangersCannotBlockAnInvite(t *testing.T) {
	e := startBehindProxy(t)
	ada := e.browser()
	ada.want(201, "POST", "/api/v1/setup", owner, nil)
	other, _ := e.member(uuid.Nil, auth.Owner)
	invite := other.invite("viewer")
	ada.want(204, "DELETE", "/api/v1/session", nil, nil)
	for i := range 110 {
		e.browser().from(fmt.Sprintf("10.7.%d.1", i), "POST", "/api/v1/session", signIn("nope"))
	}
	if st := ada.from("10.0.0.1", "POST", "/api/v1/join", joining(invite, "ada@example.com", "a long password")); st != 201 {
		t.Errorf("joining from a known browser during an attack = %d", st)
	}
}
