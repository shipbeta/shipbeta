package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shipbeta/shipbeta/internal/api"
	"github.com/shipbeta/shipbeta/internal/cli"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// terminal runs the command-line tool against the test server.
type terminal struct {
	*env
	vars      map[string]string
	dir       string
	stdin     string
	transport http.RoundTripper
}

func (e *env) terminal(token string) *terminal {
	return &terminal{env: e, dir: e.TempDir(), transport: e.srv.Client().Transport,
		vars: map[string]string{"SHIPBETA_URL": e.srv.URL, "SHIPBETA_TOKEN": token}}
}

func (c *terminal) runContext(ctx context.Context, args ...string) (code int, out, errs string) {
	c.Helper()
	var stdout, stderr bytes.Buffer
	code = cli.Run(ctx, cli.Env{Getenv: func(k string) string { return c.vars[k] }, In: strings.NewReader(c.stdin),
		Out: &stdout, Err: &stderr, HTTP: &http.Client{Transport: c.transport}, ConfigDir: c.dir}, args)
	if strings.Contains(stdout.String()+stderr.String(), "shipbeta_") {
		c.Errorf("a token was printed: %s %s", &stdout, &stderr)
	}
	return code, stdout.String(), stderr.String()
}

// ok runs a command that has to succeed and returns its output.
func (c *terminal) ok(args ...string) string {
	c.Helper()
	code, out, errs := c.runContext(c.Context(), args...)
	if code != 0 {
		c.Fatalf("shipbeta %s = %d: %s", strings.Join(args, " "), code, errs)
	}
	return out
}

func (c *terminal) fails(want string, args ...string) {
	c.Helper()
	code, out, errs := c.runContext(c.Context(), args...)
	if code == 0 || out != "" || !strings.Contains(errs, want) {
		c.Errorf("shipbeta %s = %d, output %q, want an error with %q, got: %s", strings.Join(args, " "), code, out, want, errs)
	}
}

func (e *env) token(role string) string {
	e.Helper()
	var t api.Token
	e.api("POST", "/api/v1/tokens", map[string]any{"name": "cli", "role": role}, 201, &t)
	return t.Secret
}

func (e *env) file(name string, data []byte) string {
	e.Helper()
	p := filepath.Join(e.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		e.Fatal(err)
	}
	return p
}

func bigAPK(t *testing.T) []byte {
	apk := testfiles.Read(t, "apk/classic-1.apk")
	return testfiles.Zip(t, map[string][]byte{"AndroidManifest.xml": unzip(t, apk, "AndroidManifest.xml"),
		"resources.arsc": unzip(t, apk, "resources.arsc"), "assets/pad": randomBytes(33 << 20)})
}

func TestCLIUploadAndLists(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	apk := testfiles.Path("apk/classic-1.apk")

	link := c.ok("upload", apk, "--notes", "Fixes login", "--password", "open sesame", "--limit=5", "--expires", "7d", "--label", "QA")
	if !strings.HasPrefix(link, e.srv.URL+"/i/") || strings.Count(link, "\n") != 1 {
		t.Fatalf("output = %q, want only the link", link)
	}
	if res, page := e.do("GET", strings.TrimSpace(link), "", nil); res.StatusCode != 200 || !strings.Contains(string(page), "needs a password") {
		t.Errorf("the password wasn't applied: %d", res.StatusCode)
	}

	var both struct {
		Build cli.Build
		Link  cli.Link
	}
	if err := json.Unmarshal([]byte(c.ok("upload", "--json", "--latest", testfiles.Path("apk/classic-2.apk"))), &both); err != nil {
		t.Fatal(err)
	}
	if both.Build.Version != "1.1.0" || both.Build.ID == "" || both.Link.URL == "" || both.Link.BuildID != "" {
		t.Errorf("json = %+v", both)
	}
	id := strings.TrimSpace(c.ok("upload", "--no-link", apk))
	if link := c.ok("links", "create", id); !strings.HasPrefix(link, e.srv.URL+"/i/") {
		t.Errorf("link = %q", link)
	}

	if out := c.ok("apps", "list"); !strings.Contains(out, "dev.shipbeta.sample") || !strings.Contains(out, "Sample App") {
		t.Errorf("apps:\n%s", out)
	}
	if out := c.ok("builds", "list", "dev.shipbeta.sample"); strings.Count(out, "\n") != 4 || !strings.Contains(out, "1.1.0 (2)") || !strings.Contains(out, id) {
		t.Errorf("builds:\n%s", out)
	}
	if out := c.ok("links", "list", "DEV.shipbeta.sample"); strings.Count(out, "active") != 3 || !strings.Contains(out, "QA") {
		t.Errorf("links:\n%s", out)
	}
	c.ok("links", "off", both.Link.ID)
	if res, _ := e.do("GET", both.Link.URL, "", nil); res.StatusCode != 404 {
		t.Errorf("the link still works: %d", res.StatusCode)
	}
}

func TestCLIExplainsProblems(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	apk := testfiles.Path("apk/classic-1.apk")
	c.fails("valid IPA or APK", "upload", e.file("broken.apk", []byte("not an app")))
	c.fails("IPA or APK", "upload", e.file("notes.txt", []byte("x")))
	c.fails("Upload an APK instead", "upload", e.file("app.aab", []byte("x")))
	c.fails("no such file", "upload", "missing.apk")
	c.fails("empty", "upload", e.file("empty.apk", nil))
	c.fails("Missing the file", "upload")
	c.fails("Unexpected", "upload", apk, "extra")
	c.fails("Unknown", "upload", apk, "--nope")
	c.fails("future", "upload", apk, "--expires", "2020-01-01")
	c.fails("understand", "upload", apk, "--expires", "soon")
	c.fails("8 characters", "upload", apk, "--password", "abc")
	c.fails("no app", "builds", "list", "com.example.none")
	c.fails("Not found", "links", "create", "00000000-0000-0000-0000-000000000000")
	c.fails("no command", "uplod", apk)
	e.terminal(e.token("viewer")).fails("role doesn't allow", "upload", apk)
	e.terminal("wrong").fails("refused the token", "apps", "list")

	// A build that phones will refuse is uploaded, with a warning.
	ipa := e.file("store.ipa", testfiles.IPA{Profile: map[string]any{"TeamName": "x"}}.Bytes(t))
	if code, _, errs := c.runContext(t.Context(), "upload", ipa); code != 0 || !strings.Contains(errs, "Warning: Signed for the App Store") {
		t.Errorf("App Store build = %d: %s", code, errs)
	}
}

func TestCLILogin(t *testing.T) {
	e := start(t)
	c := e.terminal("")
	c.vars = map[string]string{}
	c.fails("not connected yet", "apps", "list")
	c.stdin = "wrong"
	c.fails("refused the token", "login", e.srv.URL)
	c.fails("not connected yet", "apps", "list") // a failed login saves nothing
	c.stdin = e.token("viewer") + "\n"
	c.ok("login", e.srv.URL+"/tokens")
	c.ok("apps", "list")
	fi, err := os.Stat(filepath.Join(c.dir, "shipbeta", "config.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the saved token can be read by others: %v %v", fi.Mode(), err)
	}

	// The saved token must not go to a different server.
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		t.Errorf("sent a request to %s", r.URL.Host)
		return nil, errors.New("no")
	})
	c.vars["SHIPBETA_URL"] = "https://elsewhere.example"
	c.fails("Set both", "apps", "list")
	c.vars["SHIPBETA_URL"] = ""
	c.ok("logout")
	c.fails("not connected yet", "apps", "list")
}

func TestCLISurvivesABadConnection(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	data := bigAPK(t)
	var puts atomic.Int32
	good := c.transport
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "PUT" {
			return good.RoundTrip(r)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the storage address")
		}
		switch puts.Add(1) {
		case 1: // dies partway through
			io.CopyN(io.Discard, r.Body, 5<<20)
			r.Body.Close()
			return nil, errors.New("connection reset")
		case 2:
			io.Copy(io.Discard, r.Body)
			r.Body.Close()
			return &http.Response{StatusCode: 503, Body: http.NoBody, Header: http.Header{}, Request: r}, nil
		}
		return good.RoundTrip(r)
	})
	id := strings.TrimSpace(c.ok("upload", "--no-link", e.file("big.apk", data)))
	if puts.Load() != 5 { // three parts, two of them sent again
		t.Errorf("%d part uploads, want 5", puts.Load())
	}
	if res, got := e.do("GET", "/api/v1/builds/"+id+"/download", e.cfg.AdminToken, nil); res.StatusCode != 200 || !bytes.Equal(got, data) {
		t.Errorf("the stored file differs: %d", res.StatusCode)
	}
}

func TestCLIStopsCleanly(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	good := c.transport
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == "PUT" {
			cancel() // Ctrl-C during the upload
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return good.RoundTrip(r)
	})
	begin := time.Now()
	code, out, errs := c.runContext(ctx, "upload", e.file("big.apk", bigAPK(t)))
	if code != 130 || out != "" || !strings.Contains(errs, "Stopped") || time.Since(begin) > 5*time.Second {
		t.Errorf("code = %d after %s, output %q, %q", code, time.Since(begin), out, errs)
	}
	var open int
	e.query(&open, "SELECT count(*) FROM uploads WHERE status <> 'aborted'")
	if open != 0 {
		t.Error("the unfinished upload was left on the server")
	}
}

func TestCLIIsNotFooledByOtherServers(t *testing.T) {
	e := start(t)
	c := e.terminal("x")
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body := "<html>\x1b[2Jhello</html>"
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})
	c.fails("didn't answer like a ShipBeta server", "apps", "list")
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `{"detail":"bad \u001b[31m thing"}`
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})
	if _, _, errs := c.runContext(t.Context(), "apps", "list"); strings.Contains(errs, "\x1b") {
		t.Errorf("the server can control the terminal: %q", errs)
	}
}
