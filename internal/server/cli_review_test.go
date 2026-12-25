package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shipbeta/shipbeta/internal/cli"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func (e *env) buildCount() (n int) {
	e.Helper()
	e.query(&n, "SELECT count(*) FROM builds")
	return n
}

// Mistakes have to show up before anything is uploaded or shared.
func TestCLIRejectsBadRulesBeforeUploading(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	apk := testfiles.Path("apk/classic-1.apk")
	long := strings.Repeat("x", 101)
	c.fails("password is empty", "upload", apk, "--password", "")
	c.fails("--limit", "upload", apk, "--limit", "0")
	c.fails("--expires", "upload", apk, "--expires", "")
	c.fails("100 characters", "upload", apk, "--label", long)
	c.fails("100 characters", "upload", apk, "--password", long)
	c.fails("--limit", "upload", apk, "--limit", "1000001")
	if n := e.buildCount(); n != 0 {
		t.Errorf("%d builds were uploaded anyway", n)
	}
	c.ok("upload", apk, "--label", strings.Repeat("é", 100)) // characters, not bytes
}

func TestCLITrimsTheToken(t *testing.T) {
	e := start(t)
	e.terminal(" "+e.token("viewer")+"\n").ok("apps", "list")
}

func TestCLIRefusesRedirects(t *testing.T) {
	e := start(t)
	var leaked atomic.Bool
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		http.Redirect(w, r, e.srv.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer old.Close()
	c := e.terminal("")
	c.vars, c.stdin = map[string]string{}, e.token("developer")
	c.fails("Use "+e.srv.URL, "login", old.URL)
	if leaked.Load() {
		t.Error("login sent the token to an address that only redirects")
	}
}

func TestCLIFinishesWhenTheAnswerIsLost(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	good := c.transport
	var lost atomic.Int32
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res, err := good.RoundTrip(r)
		if strings.HasSuffix(r.URL.Path, "/complete") && lost.Add(1) == 1 && err == nil {
			res.Body.Close() // the server did its part, but the answer never arrived
			return nil, errors.New("connection reset")
		}
		return res, err
	})
	if link := c.ok("upload", testfiles.Path("apk/classic-1.apk")); !strings.HasPrefix(link, e.srv.URL) {
		t.Errorf("link = %q", link)
	}
	if n := e.buildCount(); n != 1 {
		t.Errorf("%d builds, want 1", n)
	}
}

func TestCLIGivesUpOnTime(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	good := c.transport
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/builds/") {
			<-r.Context().Done() // accepts the request and never answers
			return nil, r.Context().Err()
		}
		return good.RoundTrip(r)
	})
	begin := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	code, _, errs := c.runContext(ctx, "upload", "--timeout", "1s", testfiles.Path("apk/classic-1.apk"))
	if code != 1 || !strings.Contains(errs, "ID is") || time.Since(begin) > 5*time.Second {
		t.Errorf("code = %d after %s: %s", code, time.Since(begin), errs)
	}
}

func TestCLIStoppedWhileWaitingSaysWhatRemains(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	good := c.transport
	c.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/builds/") {
			cancel()
			return nil, context.Canceled
		}
		return good.RoundTrip(r)
	})
	if code, _, errs := c.runContext(ctx, "upload", testfiles.Path("apk/classic-1.apk")); code != 130 || !strings.Contains(errs, "already uploaded") {
		t.Errorf("code = %d: %s", code, errs)
	}
}

func TestCLIListsEveryBuild(t *testing.T) {
	e := start(t)
	c := e.terminal(e.token("developer"))
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	e.sql(`INSERT INTO builds (id, org_id, app_id, status, file_name, storage_key, size_bytes, version)
		SELECT gen_random_uuid(), org_id, app_id, 'ready', 'x', 'x', 1, n::text FROM builds, generate_series(1, 64) n WHERE id = $1`, b.ID)
	l := e.link(map[string]any{"buildId": b.ID})
	_, page := e.do("GET", l.URL, "", nil)
	e.do("GET", e.installURL(page), "", nil)
	var builds []cli.Build
	if err := json.Unmarshal([]byte(c.ok("builds", "list", "dev.shipbeta.sample", "--json")), &builds); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, x := range builds {
		seen[x.ID] = true
	}
	if len(builds) != 65 || len(seen) != 65 {
		t.Errorf("%d builds, %d different, want 65", len(builds), len(seen))
	}
}

func TestInstallCountsAreTheSameEverywhere(t *testing.T) {
	e := start(t)
	b := e.upload(testfiles.Read(t, "apk/classic-1.apk"))
	l := e.link(map[string]any{"buildId": b.ID})
	_, page := e.do("GET", l.URL, "", nil)
	e.do("GET", e.installURL(page), "", nil)
	var apps []cli.App
	if err := json.Unmarshal([]byte(e.terminal(e.token("viewer")).ok("apps", "list", "--json")), &apps); err != nil {
		t.Fatal(err)
	}
	if apps[0].LatestBuild.InstallCount != 1 {
		t.Errorf("latest build in the app list has %d installs, want 1", apps[0].LatestBuild.InstallCount)
	}
	var one cli.Build
	e.api("GET", "/api/v1/builds/"+b.ID.String(), nil, 200, &one)
	if one.InstallCount != 1 {
		t.Errorf("the build itself has %d installs, want 1", one.InstallCount)
	}
}
