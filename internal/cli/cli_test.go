package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseExpiry(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"12h":        now.Add(12 * time.Hour),
		"7d":         time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		"2026-12-25": time.Date(2026, 12, 25, 23, 59, 59, 0, time.UTC),
	} {
		if got, err := parseExpiry(in, now); err != nil || !got.Equal(want) {
			t.Errorf("%s = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0d", "-1h", "d", "2026-12-24", "2026-13-01", "tomorrow", "9999999d"} {
		if got, err := parseExpiry(in, now); err == nil {
			t.Errorf("%q was accepted as %v", in, got)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"builds.example.com":                 "https://builds.example.com",
		" https://Builds.example.com/apps/ ": "https://builds.example.com",
		"http://localhost:8090":              "http://localhost:8090",
	} {
		if got, err := normalizeURL(in); err != nil || got != want {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "https://", "ftp://x", "https://user:pass@x"} {
		if got, err := normalizeURL(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
	if !isLocal("http://127.0.0.1:1") || !isLocal("http://localhost") || isLocal("http://localhost.evil.example") {
		t.Error("isLocal is wrong")
	}
}

func TestLoginNeedsASettingsFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "[]") }))
	defer srv.Close()
	var out bytes.Buffer
	env := Env{Getenv: func(string) string { return "" }, In: strings.NewReader("secret"), Out: &out, Err: &out, HTTP: srv.Client()}
	if code := Run(t.Context(), env, []string{"login", srv.URL}); code != 1 || !strings.Contains(out.String(), "settings folder") {
		t.Errorf("code = %d: %s", code, &out)
	}
	if _, err := os.Stat("shipbeta"); err == nil {
		t.Error("the token was saved in the current folder")
	}
}

// A connection that stops moving has to be given up and tried again.
func TestStalledUploadIsRetried(t *testing.T) {
	stallTimeout = 200 * time.Millisecond
	defer func() { stallTimeout = 2 * time.Minute }()
	var tries atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tries.Add(1) == 1 {
			<-release // never answers while the test runs
			return
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("ETag", `"ok"`)
	}))
	defer srv.Close()
	defer close(release)
	name := t.TempDir() + "/f"
	os.WriteFile(name, make([]byte, 100), 0o600)
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var sent int64
	c := &client{http: srv.Client()}
	etag, err := c.sendPart(t.Context(), f, 0, part{Number: 1, Size: 100, URL: srv.URL}, func(n int64) { sent += n })
	if err != nil || etag != `"ok"` || tries.Load() != 2 || sent != 100 {
		t.Errorf("etag = %q, err = %v, %d tries, %d bytes counted", etag, err, tries.Load(), sent)
	}
}
