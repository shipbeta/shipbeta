package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"howett.net/plist"

	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/mail"
	"github.com/shipbeta/shipbeta/internal/sandbox"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

const token = "test-admin-token-0123456789"

type env struct {
	*testing.T
	srv *httptest.Server
	app *Server
	cfg config.Config
	box *testfiles.Mailbox
	ca  testfiles.DeviceCA
}

// The server starts itself again to read uploads, and in tests that's this program.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == sandbox.Command {
		sandbox.Main(os.Args[2])
	}
	auth.CheapHashesForTests()
	os.Exit(m.Run())
}

// Making keys is slow, so all tests share one certificate authority.
var deviceCA = sync.OnceValue(func() testfiles.DeviceCA { return testfiles.NewDeviceCA("Test Device CA") })

// start runs the whole application on its own temporary database. With
// SHIPBETA_TEST_S3_* set, files go to that bucket instead of a local folder.
func start(t *testing.T) *env {
	t.Helper()
	base := os.Getenv("SHIPBETA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("SHIPBETA_TEST_DATABASE_URL is not set")
	}
	t.Parallel()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		admin.Close(ctx)
	})
	u, _ := url.Parse(base)
	u.Path = "/" + name

	e := &env{T: t, box: testfiles.NewMailbox(), ca: deviceCA()}
	t.Cleanup(e.box.Close)
	e.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.app.ServeHTTP(w, r) }))
	t.Cleanup(e.srv.Close)
	e.cfg = config.Config{PublicURL: e.srv.URL, DatabaseURL: u.String(), SecretKey: bytes.Repeat([]byte("s"), 32),
		AdminToken: token, MaxUploadBytes: 50 << 20, TempDir: t.TempDir(), StorageDriver: "local", StoragePath: t.TempDir(), DeviceCA: e.ca.Cert, SourceURL: "https://github.com/shipbeta/shipbeta",
		Mail: mail.Config{Host: "127.0.0.1", Port: e.box.Port, From: "ShipBeta <builds@example.com>", Insecure: true}}
	if b := os.Getenv("SHIPBETA_TEST_S3_BUCKET"); b != "" {
		e.cfg.StorageDriver = "s3"
		e.cfg.S3 = config.S3{Endpoint: os.Getenv("SHIPBETA_TEST_S3_ENDPOINT"), Region: "us-east-1", Bucket: b, UsePathStyle: true,
			AccessKey: os.Getenv("SHIPBETA_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("SHIPBETA_TEST_S3_SECRET_KEY")}
	}
	if e.app, err = New(ctx, e.cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.app.Close() })
	return e
}

func (e *env) do(method, url, auth string, body []byte) (*http.Response, []byte) {
	e.Helper()
	if strings.HasPrefix(url, "/") {
		url = e.srv.URL + url
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		e.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if strings.Contains(url, "/api/") {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := e.srv.Client().Do(req)
	if err != nil {
		e.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		e.Fatal(err)
	}
	return res, b
}

func (e *env) api(method, path string, in any, wantStatus int, out any) {
	e.Helper()
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	res, b := e.do(method, path, token, body)
	if res.StatusCode != wantStatus {
		e.Fatalf("%s %s = %d, want %d: %s", method, path, res.StatusCode, wantStatus, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			e.Fatal(err)
		}
	}
}

func (e *env) wait(id string) api.Build {
	e.Helper()
	for range 1200 { // up to 30 seconds, for files that are hard to read
		var b api.Build
		e.api("GET", "/api/v1/builds/"+id, nil, 200, &b)
		if b.Status != "processing" {
			return b
		}
		time.Sleep(25 * time.Millisecond)
	}
	e.Fatal("build never finished processing")
	return api.Build{}
}

func (e *env) upload(file []byte) api.Build {
	e.Helper()
	res, b := e.do("PUT", "/api/v1/builds?fileName=app", token, file)
	if res.StatusCode != 201 {
		e.Fatalf("upload = %d: %s", res.StatusCode, b)
	}
	var build api.Build
	json.Unmarshal(b, &build)
	return e.wait(build.ID.String())
}

type link struct{ ID, URL string }

func (e *env) link(in map[string]any) (l link) {
	e.Helper()
	e.api("POST", "/api/v1/links", in, 201, &l)
	return l
}

var installHref = regexp.MustCompile(`class="btn" href="([^"]+)"`)

func (e *env) installURL(page []byte) string {
	e.Helper()
	m := installHref.FindSubmatch(page)
	if m == nil {
		e.Fatalf("no install button in page:\n%s", page)
	}
	return html.UnescapeString(string(m[1]))
}

func adHocIPA(t *testing.T) []byte {
	return testfiles.IPA{
		Info:    map[string]any{"CFBundleDisplayName": `Tom & "Jerry" <b>`},
		Profile: map[string]any{"ProvisionedDevices": []string{"DEVICE-1"}, "ExpirationDate": time.Now().Add(time.Hour)},
		Files:   map[string][]byte{"AppIcon60x60@2x.png": testfiles.Read(t, "ios/icon-apple.png")},
	}.Bytes(t)
}

func TestAndroidFromMultipartUploadToDownload(t *testing.T) {
	e := start(t)
	// Random padding pushes the file past one 16 MB part.
	apk := testfiles.Read(t, "apk/classic-1.apk")
	file := testfiles.Zip(t, map[string][]byte{
		"AndroidManifest.xml": unzip(t, apk, "AndroidManifest.xml"), "resources.arsc": unzip(t, apk, "resources.arsc"),
		"assets/pad": randomBytes(17 << 20)})

	var up struct {
		ID    string
		Parts []api.UploadPart
	}
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "app.apk", "sizeBytes": len(file), "notes": "Fixes <login>"}, 201, &up)
	if len(up.Parts) != 2 {
		t.Fatalf("got %d parts, want 2", len(up.Parts))
	}
	var done []map[string]any
	for off, i := 0, 0; i < len(up.Parts); i++ {
		p := up.Parts[i]
		res, b := e.do("PUT", p.URL, "", file[off:off+int(p.Size)])
		if res.StatusCode != 200 {
			t.Fatalf("part %d = %d: %s", p.Number, res.StatusCode, b)
		}
		off += int(p.Size)
		done = append(done, map[string]any{"number": p.Number, "etag": res.Header.Get("ETag")})
	}
	path := "/api/v1/uploads/" + up.ID + "/complete"
	e.api("POST", path, map[string]any{"parts": done[:1]}, 422, nil) // a mistake can be corrected
	var b api.Build
	e.api("POST", path, map[string]any{"parts": done}, 201, &b)
	e.api("POST", path, map[string]any{"parts": done}, 404, nil) // but it completes only once
	if b = e.wait(b.ID.String()); b.Status != "ready" || b.Name != "Sample App" || b.Version != "1.0.0" || b.SHA256 == "" {
		t.Fatalf("build = %+v", b)
	}

	l := e.link(map[string]any{"buildId": b.ID})
	res, page := e.do("GET", l.URL, "", nil)
	if res.StatusCode != 200 || !strings.Contains(string(page), "Android 7.0 or later") || !strings.Contains(string(page), "Fixes &lt;login&gt;") {
		t.Fatalf("page = %d\n%s", res.StatusCode, page)
	}
	res, got := e.do("GET", e.installURL(page), "", nil)
	if res.StatusCode != 200 || !bytes.Equal(got, file) {
		t.Fatalf("download = %d, %d bytes", res.StatusCode, len(got))
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Errorf("content type = %q", ct)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, "Sample App-1.0.0-1.apk") {
		t.Errorf("disposition = %q", cd)
	}
}

// Follows the same requests an iPhone makes: no cookies or login after the page.
func TestIOSInstallFlow(t *testing.T) {
	e := start(t)
	file := adHocIPA(t)
	b := e.upload(file)
	if b.Status != "ready" || b.Signing != "ad_hoc" {
		t.Fatalf("build = %+v", b)
	}
	l := e.link(map[string]any{"buildId": b.ID})
	pageRes, page := e.do("GET", l.URL, "", nil)
	nonce := regexp.MustCompile(`<script nonce="([^"]+)">`).FindSubmatch(page)
	if nonce == nil || !strings.Contains(pageRes.Header.Get("Content-Security-Policy"), "script-src 'nonce-"+string(nonce[1])+"'") {
		t.Error("the browser check script would be blocked by the page's own security policy")
	}
	itms, err := url.Parse(e.installURL(page))
	if err != nil || itms.Scheme != "itms-services" || itms.Query().Get("action") != "download-manifest" {
		t.Fatalf("install link = %v, %v", itms, err)
	}
	res, raw := e.do("GET", itms.Query().Get("url"), "", nil)
	if res.StatusCode != 200 {
		t.Fatalf("manifest = %d", res.StatusCode)
	}
	var m struct {
		Items []struct {
			Assets []struct {
				Kind string `plist:"kind"`
				URL  string `plist:"url"`
			} `plist:"assets"`
			Metadata map[string]string `plist:"metadata"`
		} `plist:"items"`
	}
	if _, err := plist.Unmarshal(raw, &m); err != nil || len(m.Items) != 1 {
		t.Fatalf("manifest: %v\n%s", err, raw)
	}
	md := m.Items[0].Metadata
	if md["bundle-identifier"] != "dev.shipbeta.sample" || md["bundle-version"] != "1.2.3" || md["title"] != `Tom & "Jerry" <b>` || md["kind"] != "software" {
		t.Errorf("metadata = %v", md)
	}
	for _, a := range m.Items[0].Assets {
		res, got := e.do("GET", a.URL, "", nil)
		if res.StatusCode != 200 {
			t.Errorf("%s = %d", a.Kind, res.StatusCode)
		}
		if a.Kind == "software-package" && !bytes.Equal(got, file) {
			t.Error("the downloaded IPA differs from the upload")
		}
	}
	if len(m.Items[0].Assets) != 3 {
		t.Errorf("got %d assets, want 3", len(m.Items[0].Assets))
	}
}

func TestClosedLinksRefuseEverything(t *testing.T) {
	e := start(t)
	ios := e.upload(adHocIPA(t))
	android := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())

	for name, closeLink := range map[string]func(l link){
		"revoked": func(l link) { e.api("DELETE", "/api/v1/links/"+l.ID, nil, 204, nil) },
		"expired": func(l link) {
			if _, err := db.Exec(t.Context(), "UPDATE share_links SET expires_at = now() - interval '1 second' WHERE id = $1", l.ID); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for _, b := range []api.Build{ios, android} {
			l := e.link(map[string]any{"buildId": b.ID})
			_, page := e.do("GET", l.URL, "", nil)
			target := e.installURL(page) // obtained while the link still worked
			if u, _ := url.Parse(target); u.Scheme == "itms-services" {
				target = u.Query().Get("url")
			}
			closeLink(l)
			for _, u := range []string{l.URL, target, target[:strings.LastIndex(target, "/")] + "/icon.png", l.URL + "/qr.png"} {
				if res, body := e.do("GET", u, "", nil); res.StatusCode != 404 || bytes.Contains(body, []byte(b.Name)) {
					t.Errorf("%s: GET %s = %d", name, u, res.StatusCode)
				}
			}
		}
	}
}

func TestTicketsOnlyWorkForTheirLink(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	one, two := e.link(map[string]any{"buildId": b.ID}), e.link(map[string]any{"buildId": b.ID})
	_, page := e.do("GET", one.URL, "", nil)
	target := e.installURL(page)
	for _, u := range []string{strings.Replace(target, one.URL, two.URL, 1), one.URL + "/forged.ticket/download"} {
		if res, _ := e.do("GET", u, "", nil); res.StatusCode != 404 {
			t.Errorf("GET %s = %d", u, res.StatusCode)
		}
	}
}

func TestLatestLinkFollowsNewBuilds(t *testing.T) {
	e := start(t)
	first := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	latest := e.link(map[string]any{"buildId": first.ID, "latest": true})
	fixed := e.link(map[string]any{"buildId": first.ID})
	second := e.upload(testfiles.Read(t, "apk/classic-2.apk"))
	if *first.AppID != *second.AppID {
		t.Fatal("two versions of one app became two apps")
	}
	for l, want := range map[link]string{latest: "Version 1.1.0 (2)", fixed: "Version 1.0.0 (1)"} {
		if _, page := e.do("GET", l.URL, "", nil); !strings.Contains(string(page), want) {
			t.Errorf("page does not show %q", want)
		}
	}
}

func TestUninstallableBuildsExplainWhy(t *testing.T) {
	e := start(t)
	for want, profile := range map[string]map[string]any{
		"signed for installing": {"TeamName": "App Store build"},
		"has expired":           {"ProvisionedDevices": []string{"A"}, "ExpirationDate": time.Now().Add(-time.Hour)},
	} {
		b := e.upload(testfiles.IPA{Profile: profile}.Bytes(t))
		_, page := e.do("GET", e.link(map[string]any{"buildId": b.ID}).URL, "", nil)
		if !strings.Contains(string(page), want) || installHref.Match(page) {
			t.Errorf("page should say %q and hide the button:\n%s", want, page)
		}
	}
	if b := e.upload([]byte("not an app")); b.Status != "failed" || !strings.Contains(b.Error, "valid IPA or APK") {
		t.Errorf("build = %+v", b)
	} else {
		e.api("POST", "/api/v1/links", map[string]any{"buildId": b.ID}, 409, nil)
	}
}

func TestAPIRequiresToken(t *testing.T) {
	e := start(t)
	for _, ep := range privateEndpoints(t) {
		for _, auth := range []string{"", "wrong"} {
			if res, _ := e.do(ep.method, ep.at(uuid.Nil), auth, []byte("{}")); res.StatusCode != 401 {
				t.Errorf("%s %s with token %q = %d", ep.method, ep.path, auth, res.StatusCode)
			}
		}
	}
}

func TestLimitsAndCancel(t *testing.T) {
	e := start(t)
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "a", "sizeBytes": 51 << 20}, 422, nil)
	if res, _ := e.do("PUT", "/api/v1/builds", token, make([]byte, 50<<20+1)); res.StatusCode != 422 {
		t.Errorf("oversized upload = %d", res.StatusCode)
	}
	var up struct{ ID string }
	e.api("POST", "/api/v1/uploads", map[string]any{"fileName": "a", "sizeBytes": 10}, 201, &up)
	e.api("DELETE", "/api/v1/uploads/"+up.ID, nil, 204, nil)
	e.api("DELETE", "/api/v1/uploads/"+up.ID, nil, 404, nil)
}

func TestResumesAfterRestart(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	db, err := pgx.Connect(t.Context(), e.cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	e.app.Close()
	for _, sql := range []string{"UPDATE builds SET status = 'processing', app_id = NULL",
		"UPDATE river_job SET state = 'available', finalized_at = NULL, attempt = 0 WHERE kind = 'process_build'"} {
		if _, err := db.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	if e.app, err = New(t.Context(), e.cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if b = e.wait(b.ID.String()); b.Status != "ready" {
		t.Errorf("build = %+v", b)
	}
}

func TestMemoryBombOnlyFailsItsOwnBuild(t *testing.T) {
	e := start(t)
	if b := e.upload(testfiles.MemoryBomb(t)); b.Status != "failed" || !strings.Contains(b.Error, "too much memory") {
		t.Errorf("build = %+v", b)
	}
	if b := e.upload(testfiles.Read(t, "apk/classic-1.apk")); b.Status != "ready" {
		t.Errorf("the next build = %+v", b)
	}
}
