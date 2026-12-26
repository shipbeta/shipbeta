package server

import (
	"bytes"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func (e *env) group(name string, emails ...string) api.Group {
	e.Helper()
	var g api.Group
	e.api("POST", "/api/v1/groups", map[string]any{"name": name}, 201, &g)
	if len(emails) > 0 {
		e.api("POST", "/api/v1/groups/"+g.ID.String()+"/testers", map[string]any{"emails": emails}, 200, nil)
	}
	for _, x := range e.groups() {
		if x.ID == g.ID {
			return x
		}
	}
	e.Fatal("the new group isn't listed")
	return g
}

func (e *env) groups() (out []api.Group) {
	e.Helper()
	e.api("GET", "/api/v1/groups", nil, 200, &out)
	return out
}

// mails waits until exactly n emails have arrived in total.
func (e *env) mails(n int) []testfiles.Mail {
	e.Helper()
	e.eventually("emails arrive", func() bool { return len(e.box.All()) >= n })
	time.Sleep(150 * time.Millisecond) // catches one too many
	got := e.box.All()
	if len(got) != n {
		e.Fatalf("%d emails, want %d: %+v", len(got), n, got)
	}
	return got
}

// linkIn returns the address behind the button of an email.
func linkIn(t *testing.T, m testfiles.Mail) string {
	t.Helper()
	for _, line := range strings.Split(m.Text, "\n") {
		if strings.HasPrefix(line, "https://") {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("no link in email:\n%s", m.Text)
	return ""
}

// open follows redirects and returns the final address and page. Like the script
// on the page, it posts the part of an emailed link that comes after "#".
func (b browser) open(link string) (string, string) {
	b.Helper()
	if address, token, ok := strings.Cut(link, "#t="); ok {
		res, err := b.client.PostForm(address, url.Values{"token": {token}})
		if err != nil {
			b.Fatal(err)
		}
		defer res.Body.Close()
		to, err := res.Location()
		if err != nil {
			var buf bytes.Buffer
			buf.ReadFrom(res.Body)
			return address, buf.String()
		}
		link = to.String()
	}
	for range 5 {
		req, _ := http.NewRequest("GET", link, nil)
		res, err := b.client.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		var buf bytes.Buffer
		buf.ReadFrom(res.Body)
		res.Body.Close()
		to, err := res.Location()
		if err != nil {
			return link, buf.String()
		}
		link = to.String()
	}
	b.Fatal("too many redirects")
	return "", ""
}

func TestGroupLinkIsOnlyForItsTesters(t *testing.T) {
	e := start(t)
	build := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	// A long name: "QA" also turns up by chance in the page's random nonce.
	qa := e.group("Quality team", "Ben B <ben@example.com>", "cleo@example.com")
	other := e.group("Others", "dan@example.com")
	l := e.link(map[string]any{"buildId": build.ID, "groupId": qa.ID})

	b := e.browser()
	if _, p := b.page(l.URL); !strings.Contains(p, "for invited testers") || strings.Contains(p, "Sample App") || strings.Contains(p, "Quality team") {
		t.Fatalf("the page gives something away:\n%s", p)
	}
	ask := func(b browser, email string) string {
		res, err := b.client.PostForm(l.URL, url.Values{"email": {email}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var buf bytes.Buffer
		buf.ReadFrom(res.Body)
		return strings.ReplaceAll(buf.String(), email, "EMAIL")
	}
	// Outsiders get the same answer as testers, but no email.
	stranger, known := ask(b, "stranger@example.com"), ask(b, "BEN@example.com")
	ask(b, "dan@example.com")
	if stripNonce(stranger) != stripNonce(known) || !strings.Contains(known, "Check your email") {
		t.Errorf("the answers differ:\n%s\n%s", stranger, known)
	}
	m := e.mails(1)[0]
	if m.To != "ben@example.com" {
		t.Fatalf("mail to %s", m.To)
	}
	signIn := linkIn(t, m)
	final, p := b.open(signIn)
	if final != l.URL || !installHref.MatchString(p) {
		t.Fatalf("after signing in: %s\n%s", final, p)
	}
	target := e.installURL([]byte(p))
	if res, _ := e.do("GET", target, "", nil); res.StatusCode != 200 { // phones download without cookies
		t.Errorf("download = %d", res.StatusCode)
	}
	if got := e.groups(); !slices.ContainsFunc(got, func(g api.Group) bool {
		return g.ID == qa.ID && slices.ContainsFunc(g.Testers, func(x api.Tester) bool {
			return x.Email == "ben@example.com" && x.Name == "Ben B" && x.LastInstall == "Sample App 1.0.0" && x.LastInstallAt != nil
		})
	}) {
		t.Errorf("the install isn't shown: %+v", got)
	}

	// Another group's link stays closed.
	o := e.link(map[string]any{"buildId": build.ID, "groupId": other.ID})
	if _, p := b.page(o.URL); installHref.MatchString(p) {
		t.Error("a tester opened another group's link")
	}
	if _, p := b.open(strings.Replace(signIn, l.URL, o.URL, 1)); installHref.MatchString(p) {
		t.Error("a sign-in link worked for another link")
	}

	// Removing someone locks them out right away, even with an open page.
	ben := slices.IndexFunc(qa.Testers, func(x api.Tester) bool { return x.Email == "ben@example.com" })
	e.api("DELETE", "/api/v1/groups/"+qa.ID.String()+"/testers/"+qa.Testers[ben].ID.String(), nil, 204, nil)
	if _, p := b.page(l.URL); installHref.MatchString(p) {
		t.Error("a removed tester can still open the link")
	}
	if res, _ := e.do("GET", target, "", nil); res.StatusCode != 404 {
		t.Errorf("a removed tester can still download: %d", res.StatusCode)
	}
	if _, p := e.browser().open(signIn); installHref.MatchString(p) {
		t.Error("a removed tester's sign-in link still works")
	}

	// Deleting the group must close its links, never open them to everyone.
	e.api("DELETE", "/api/v1/groups/"+qa.ID.String(), nil, 204, nil)
	if res, _ := e.do("GET", l.URL, "", nil); res.StatusCode != 404 {
		t.Errorf("the deleted group's link = %d", res.StatusCode)
	}
}

func stripNonce(s string) string {
	return regexp.MustCompile(`nonce="[^"]*"`).ReplaceAllString(s, "")
}

func TestNewBuildEmails(t *testing.T) {
	e := start(t)
	one := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	qa := e.group("QA", "ben@example.com", "cleo@example.com")
	design := e.group("Design", "ben@example.com")
	latest := e.link(map[string]any{"buildId": one.ID, "latest": true, "groupId": qa.ID, "notify": true})
	first := e.mails(2) // creating the link tells the group about the current build
	if first[0].Subject != "Sample App 1.0.0 (1) is ready to test" || first[0].Unsubscribe == "" {
		t.Errorf("mail = %+v", first[0])
	}
	e.link(map[string]any{"buildId": one.ID, "latest": true, "groupId": design.ID, "notify": true})
	e.mails(3)
	e.link(map[string]any{"buildId": one.ID, "latest": true, "groupId": qa.ID}) // without email

	// Ben is in both groups and gets one email. Notes are text, not HTML.
	res, body := e.do("PUT", "/api/v1/builds?notes=%3Cb%3EFixes%3C/b%3E", token, testfiles.Read(t, "apk/classic-2.apk"))
	if res.StatusCode != 201 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	all := e.mails(5)[3:]
	to := []string{all[0].To, all[1].To}
	slices.Sort(to)
	if !slices.Equal(to, []string{"ben@example.com", "cleo@example.com"}) || !strings.Contains(all[0].Subject, "1.1.0 (2)") ||
		!strings.Contains(all[0].HTML, "&lt;b&gt;Fixes") || !strings.Contains(all[0].Text, "<b>Fixes") {
		t.Errorf("mails = %+v", all)
	}
	cleo := all[slices.IndexFunc(all, func(m testfiles.Mail) bool { return m.To == "cleo@example.com" })]
	if _, p := e.browser().open(linkIn(t, cleo)); !strings.Contains(p, "Version 1.1.0") {
		t.Errorf("the emailed link shows:\n%s", p)
	}

	// Opening the unsubscribe page changes nothing; mail scanners do that.
	b := e.browser()
	if _, p := b.open(cleo.Unsubscribe); !strings.Contains(p, "Stop emails about new builds") {
		t.Errorf("unsubscribe page:\n%s", p)
	}
	if res, _ := e.do("POST", cleo.Unsubscribe, "", []byte("List-Unsubscribe=One-Click")); res.StatusCode != 200 {
		t.Errorf("one-click unsubscribe = %d", res.StatusCode)
	}
	e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	if last := e.mails(6)[5]; last.To != "ben@example.com" {
		t.Errorf("mail went to %s", last.To)
	}
	if res, err := b.client.PostForm(cleo.Unsubscribe, url.Values{"again": {"1"}}); err != nil || res.StatusCode != 200 {
		t.Errorf("subscribing again = %v %v", res, err)
	}

	// Turning off links stops their emails.
	e.api("DELETE", "/api/v1/links/"+latest.ID, nil, 204, nil)
	e.upload(testfiles.Read(t, "apk/classic-2.apk"))
	if last := e.mails(7)[6]; last.To != "ben@example.com" { // still in Design
		t.Errorf("mail went to %s", last.To)
	}
}

func TestGroupRules(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA")
	e.api("POST", "/api/v1/groups", map[string]any{"name": "qa"}, 409, nil)
	e.api("POST", "/api/v1/groups/"+g.ID.String()+"/testers", map[string]any{"emails": []string{"ok@example.com", "not an address"}}, 422, nil)
	if n := len(e.groups()[0].Testers); n != 0 {
		t.Errorf("%d testers were added from a list with a mistake", n)
	}
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "groupId": g.ID, "password": "open sesame"}, 422, nil)
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "notify": true}, 422, nil)
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "groupId": uuid.New()}, 404, nil)
	l := e.link(map[string]any{"buildId": b.ID, "groupId": g.ID})
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"password": "open sesame"}, 422, nil)
	open := e.link(map[string]any{"buildId": b.ID})
	e.api("PUT", "/api/v1/links/"+open.ID, map[string]any{"notify": true}, 422, nil)
}

func TestWithoutEmail(t *testing.T) {
	e := start(t)
	e.cfg.Mail.Host = ""
	e.restart()
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID, "groupId": g.ID}, 422, nil)
	br := e.browser()
	if br.session().CanEmail {
		t.Error("the dashboard would offer email")
	}
	br.want(422, "POST", "/api/v1/password-reset", map[string]any{"email": "a@example.com"}, nil)
	e.link(map[string]any{"buildId": b.ID}) // everything else still works
}

func TestForgottenPassword(t *testing.T) {
	e := start(t)
	ada := e.browser()
	ada.want(201, "POST", "/api/v1/setup", owner, nil)
	b := e.browser()
	b.want(202, "POST", "/api/v1/password-reset", map[string]any{"email": "nobody@example.com"}, nil)
	b.want(202, "POST", "/api/v1/password-reset", map[string]any{"email": " ADA@example.com"}, nil)
	link := linkIn(t, e.mails(1)[0])
	address, token, _ := strings.Cut(link, "#")
	if address != e.srv.URL+"/reset" {
		t.Errorf("link = %s", link)
	}
	b.want(404, "PUT", "/api/v1/password-reset", map[string]any{"token": "x" + token, "password": "a new password"}, nil)
	b.want(422, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "short"}, nil)
	b.want(204, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "a new password"}, nil)
	b.want(404, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "another password"}, nil)
	ada.want(401, "GET", "/api/v1/apps", nil, nil) // signed out everywhere
	b.want(200, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a new password"}, nil)
}

func TestInviteByEmail(t *testing.T) {
	e := start(t)
	ada, _ := e.member(e.org(), auth.Owner)
	var i api.Invite
	ada.want(201, "POST", "/api/v1/invites", map[string]any{"label": "Ben", "role": "viewer", "email": "ben@example.com"}, &i)
	if m := e.mails(1)[0]; !i.Emailed || m.To != "ben@example.com" || linkIn(t, m) != i.URL {
		t.Errorf("invite = %+v, mail = %+v", i, m)
	}
	e.box.Refuse("gone@example.com")
	i = api.Invite{}
	ada.want(201, "POST", "/api/v1/invites", map[string]any{"label": "Gone", "role": "viewer", "email": "gone@example.com"}, &i)
	if i.Emailed || i.URL == "" {
		t.Errorf("a failed email has to leave a link to copy: %+v", i)
	}
}

const udid = "00008150-000A1B2C3D4E001E"

// register follows the steps on the page like an iPhone, and returns the final page.
func (b browser) register(page, name, udid string) string {
	b.Helper()
	action := between(page, `action="`, `"`)
	if action == "" {
		b.Fatalf("no registration form in:\n%s", page)
	}
	st, profile := b.send("GET", action+"?name="+url.QueryEscape(name), nil, nil)
	if st != 200 {
		b.Fatalf("profile = %d: %s", st, profile)
	}
	target, answer := b.ca.Phone(profile, udid, "iPhone18,3")
	// iOS sends this itself: no cookies, no Origin.
	plain := &http.Client{Transport: b.srv.Client().Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := plain.Post(target, "application/pkcs7-signature", bytes.NewReader(answer))
	if err != nil {
		b.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 301 {
		b.Fatalf("response = %d", res.StatusCode)
	}
	_, final := b.open(res.Header.Get("Location"))
	return final
}

func between(s, from, to string) string {
	_, s, ok := strings.Cut(s, from)
	if !ok {
		return ""
	}
	s, _, _ = strings.Cut(s, to)
	return s
}

func ipaFor(t *testing.T, version string, devices ...string) []byte {
	return testfiles.IPA{Info: map[string]any{"CFBundleShortVersionString": version},
		Profile: map[string]any{"ProvisionedDevices": devices, "ExpirationDate": time.Now().Add(time.Hour)}}.Bytes(t)
}

func TestRegisterFromInstallPage(t *testing.T) {
	e := start(t)
	first := e.upload(ipaFor(t, "1.0", "SOMEONE-ELSE"))
	l := e.link(map[string]any{"buildId": first.ID, "latest": true})
	b := e.browser()
	_, p := b.page(l.URL)
	if !strings.Contains(p, "Register your iPhone") || !installHref.MatchString(p) {
		t.Fatalf("page:\n%s", p)
	}
	_, form := b.page(e.srv.URL + strings.TrimPrefix(between(p, `developer has added to it. <a href="`, `"`), e.srv.URL))
	p = b.register(form, " Ben  B ", udid)
	if !strings.Contains(p, "include your iPhone 17 yet") || installHref.MatchString(p) {
		t.Fatalf("after registering:\n%s", p)
	}

	var list []api.Device
	e.api("GET", "/api/v1/devices", nil, 200, &list)
	if len(list) != 1 || list[0].Name != "Ben B" || list[0].Model != "iPhone 17" || list[0].UDID != udid || list[0].ExportedAt != nil {
		t.Fatalf("devices = %+v", list)
	}
	var got api.Build
	e.api("GET", "/api/v1/builds/"+first.ID.String(), nil, 200, &got)
	if got.Devices == nil || got.Devices.Registered != 1 || got.Devices.Included != 0 {
		t.Errorf("coverage = %+v", got.Devices)
	}
	var out struct {
		Count   int
		Content string
	}
	e.api("POST", "/api/v1/device-export", map[string]any{"onlyNew": true}, 200, &out)
	if out.Count != 1 || out.Content != "Device ID\tDevice Name\tDevice Platform\n"+udid+"\tBen B (iPhone 17)\tios\n" {
		t.Errorf("export = %+v", out)
	}
	e.api("POST", "/api/v1/device-export", map[string]any{"onlyNew": true}, 200, &out)
	if out.Count != 0 {
		t.Error("an exported device still counts as new")
	}

	// The next build includes the phone, and the page says so.
	second := e.upload(ipaFor(t, "1.1", strings.ToLower(udid)))
	if _, p := b.page(l.URL); !strings.Contains(p, "Ready to install on your iPhone 17") || !installHref.MatchString(p) {
		t.Errorf("page for the new build:\n%s", p)
	}
	e.api("GET", "/api/v1/builds/"+second.ID.String(), nil, 200, &got)
	if got.Devices == nil || got.Devices.Included != 1 {
		t.Errorf("coverage = %+v", got.Devices)
	}

	// Once deleted, the phone isn't recognized anymore.
	e.api("DELETE", "/api/v1/devices/"+list[0].ID.String(), nil, 204, nil)
	if _, p := b.page(l.URL); strings.Contains(p, "iPhone 17") {
		t.Error("a deleted device is still recognized")
	}
}

func TestDeviceLink(t *testing.T) {
	e := start(t)
	var l struct{ URL string }
	e.api("GET", "/api/v1/device-link", nil, 200, &l)
	if l.URL != "" {
		t.Fatalf("link = %s", l.URL)
	}
	e.api("POST", "/api/v1/device-link", nil, 200, &l)
	b := e.browser()
	_, form := b.page(l.URL)
	if p := b.register(form, "Cleo", udid); !strings.Contains(p, "Your iPhone 17 is registered") {
		t.Errorf("done page:\n%s", p)
	}
	b.register(form, "Someone else", udid) // the same phone again
	var list []api.Device
	e.api("GET", "/api/v1/devices", nil, 200, &list)
	if len(list) != 1 || list[0].Name != "Cleo" {
		t.Errorf("devices = %+v", list)
	}
	old := l.URL
	action := between(form, `action="`, `"`)
	e.api("POST", "/api/v1/device-link", nil, 200, &l)
	if st, _ := b.page(old); st != 404 || l.URL == old {
		t.Errorf("the replaced link = %d", st)
	}
	if st, _ := b.send("GET", action, nil, nil); st != 404 {
		t.Errorf("a registration that was already open = %d", st)
	}
	e.api("DELETE", "/api/v1/device-link", nil, 204, nil)
	if st, _ := b.page(l.URL); st != 404 {
		t.Errorf("the link after turning it off = %d", st)
	}
}

func TestRegistrationRefusesImpostors(t *testing.T) {
	e := start(t)
	var l struct{ URL string }
	e.api("POST", "/api/v1/device-link", nil, 200, &l)
	b := e.browser()
	_, form := b.page(l.URL)
	_, profile := b.send("GET", between(form, `action="`, `"`), nil, nil)
	target, _ := e.ca.Phone(profile, udid, "iPhone18,3")
	_, forged := testfiles.NewDeviceCA("Test Device CA").Phone(profile, udid, "iPhone18,3")
	_, otherForm := b.page(l.URL)
	_, otherProfile := b.send("GET", between(otherForm, `action="`, `"`), nil, nil)
	_, replayed := e.ca.Phone(otherProfile, udid, "iPhone18,3")
	for name, body := range map[string][]byte{"forged": forged, "replayed": replayed, "junk": []byte("x"), "huge": make([]byte, 1<<20)} {
		if res, _ := e.do("POST", target, "", body); res.StatusCode != 400 {
			t.Errorf("%s = %d", name, res.StatusCode)
		}
	}
	var list []api.Device
	e.api("GET", "/api/v1/devices", nil, 200, &list)
	if len(list) != 0 {
		t.Errorf("devices = %+v", list)
	}
}

func TestTurningOnEmailLater(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	l := e.link(map[string]any{"buildId": b.ID, "groupId": g.ID})
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"notify": true}, 200, nil)
	e.mails(1)
	e.api("PUT", "/api/v1/links/"+l.ID, map[string]any{"notify": true, "name": "x"}, 200, nil)
	e.mails(1) // other changes don't send it again
}

func TestUnsubscribingLasts(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	e.link(map[string]any{"buildId": b.ID, "latest": true, "groupId": g.ID, "notify": true})
	stop := e.mails(1)[0].Unsubscribe
	e.do("POST", stop, "", nil)
	e.api("DELETE", "/api/v1/groups/"+g.ID.String()+"/testers/"+g.Testers[0].ID.String(), nil, 204, nil)
	again := e.group("Beta", "BEN@example.com")
	if !again.Testers[0].Unsubscribed {
		t.Error("someone who opted out is subscribed again")
	}
	e.link(map[string]any{"buildId": b.ID, "latest": true, "groupId": again.ID, "notify": true})
	time.Sleep(300 * time.Millisecond)
	e.mails(1)
	if res, _ := e.do("GET", stop, "", nil); res.StatusCode != 200 {
		t.Errorf("the old unsubscribe link = %d", res.StatusCode)
	}
}

func TestEmailsNameTheBuildTheyOpen(t *testing.T) {
	e := start(t)
	old := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	e.upload(testfiles.Read(t, "apk/classic-2.apk"))
	g := e.group("QA", "ben@example.com")
	e.link(map[string]any{"buildId": old.ID, "latest": true, "groupId": g.ID, "notify": true})
	if m := e.mails(1)[0]; !strings.Contains(m.Subject, "1.1.0") {
		t.Errorf("subject = %s, but the link opens 1.1.0", m.Subject)
	}
	// An older upload that finishes last isn't news.
	e.sql("UPDATE builds SET status = 'processing' WHERE id = $1", old.ID)
	e.sql("INSERT INTO river_job (args, kind, max_attempts, queue, state) SELECT args, kind, max_attempts, queue, 'available' FROM river_job WHERE kind = 'process_build' AND args->>'buildId' = $1", old.ID.String())
	if b := e.wait(old.ID.String()); b.Status != "ready" {
		t.Fatalf("build = %+v", b)
	}
	time.Sleep(300 * time.Millisecond)
	e.mails(1)
}

func TestNoEmailsForBuildsThatCannotBeInstalled(t *testing.T) {
	e := start(t)
	good := e.upload(ipaFor(t, "1.0", "A"))
	g := e.group("QA", "ben@example.com")
	e.link(map[string]any{"buildId": good.ID, "latest": true, "groupId": g.ID, "notify": true})
	e.mails(1)
	store := e.upload(testfiles.IPA{Profile: map[string]any{"TeamName": "x"}}.Bytes(t))
	time.Sleep(300 * time.Millisecond)
	e.mails(1)
	e.api("POST", "/api/v1/links", map[string]any{"buildId": store.ID, "groupId": g.ID, "notify": true}, 422, nil)
}

func TestExpiredEmailLinkForSignedInTester(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	g := e.group("QA", "ben@example.com")
	l := e.link(map[string]any{"buildId": b.ID, "groupId": g.ID, "notify": true})
	ben := e.browser()
	ben.open(linkIn(t, e.mails(1)[0]))
	expired, err := access.New(e.cfg.SecretKey).TesterLogin.Sign(access.Tester{ID: g.Testers[0].ID, Link: uuid.MustParse(l.ID)}, -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, p := ben.open(l.URL + "#t=" + expired); !installHref.MatchString(p) {
		t.Errorf("a signed-in tester has to sign in again:\n%s", p)
	}
	if _, p := e.browser().open(l.URL + "#t=" + expired); !strings.Contains(p, "has expired") || installHref.MatchString(p) {
		t.Errorf("an expired link opened the page:\n%s", p)
	}
}

// Moving someone between groups at the same moment must not lose them.
func TestMovingTestersBetweenGroups(t *testing.T) {
	e := start(t)
	qa, beta := e.group("QA"), e.group("Beta")
	filler := make([]string, 60)
	for i := range filler {
		filler[i] = uuid.NewString() + "@example.com"
	}
	for range 8 {
		var out struct{ Added int }
		e.api("POST", "/api/v1/groups/"+qa.ID.String()+"/testers", map[string]any{"emails": []string{"ben@example.com"}}, 200, &out)
		var ben uuid.UUID
		for _, g := range e.groups() {
			for _, x := range g.Testers {
				if x.Email == "ben@example.com" {
					ben = x.ID
				}
			}
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			e.api("POST", "/api/v1/groups/"+beta.ID.String()+"/testers", map[string]any{"emails": append([]string{"ben@example.com"}, filler...)}, 200, nil)
		})
		wg.Go(func() {
			e.do("DELETE", "/api/v1/groups/"+qa.ID.String()+"/testers/"+ben.String(), token, nil)
		})
		wg.Wait()
		found := false
		for _, g := range e.groups() {
			found = found || g.ID == beta.ID && slices.ContainsFunc(g.Testers, func(x api.Tester) bool { return x.Email == "ben@example.com" })
		}
		if !found {
			t.Fatal("ben was added to Beta, but is gone")
		}
		for _, g := range e.groups() {
			for _, x := range g.Testers {
				if g.ID == beta.ID && x.Email == "ben@example.com" {
					e.do("DELETE", "/api/v1/groups/"+beta.ID.String()+"/testers/"+x.ID.String(), token, nil)
				}
			}
		}
	}
}

func TestResetAlsoClearsFailedAttempts(t *testing.T) {
	e := start(t)
	e.browser().want(201, "POST", "/api/v1/setup", owner, nil)
	b := e.browser()
	for range 10 {
		b.want(401, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "nope"}, nil)
	}
	b.want(202, "POST", "/api/v1/password-reset", map[string]any{"email": "ada@example.com"}, nil)
	_, token, _ := strings.Cut(linkIn(t, e.mails(1)[0]), "#")
	b.want(204, "PUT", "/api/v1/password-reset", map[string]any{"token": token, "password": "a new password"}, nil)
	b.want(200, "POST", "/api/v1/session", map[string]any{"email": "ada@example.com", "password": "a new password"}, nil)
}
