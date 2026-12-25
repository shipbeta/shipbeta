package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shipbeta/shipbeta/internal/version"
)

type client struct {
	http       *http.Client
	url, token string
}

type App struct {
	ID           string `json:"id"`
	Platform     string `json:"platform"`
	BundleID     string `json:"bundleId"`
	Name         string `json:"name"`
	BuildCount   int    `json:"buildCount"`
	InstallCount int    `json:"installCount"`
	LatestBuild  *Build `json:"latestBuild,omitempty"`
}

type Build struct {
	ID             string    `json:"id"`
	AppID          string    `json:"appId,omitempty"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	Name           string    `json:"name,omitempty"`
	Version        string    `json:"version,omitempty"`
	BuildNumber    string    `json:"buildNumber,omitempty"`
	InstallProblem string    `json:"installProblem,omitempty"`
	SizeBytes      int64     `json:"sizeBytes"`
	SHA256         string    `json:"sha256,omitempty"`
	InstallCount   int       `json:"installCount"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (b Build) label() string {
	if b.BuildNumber == "" || b.BuildNumber == b.Version {
		return b.Version
	}
	return b.Version + " (" + b.BuildNumber + ")"
}

type Link struct {
	ID           string     `json:"id"`
	URL          string     `json:"url"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	BuildID      string     `json:"buildId,omitempty"`
	HasPassword  bool       `json:"hasPassword"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	InstallLimit *int       `json:"installLimit,omitempty"`
	InstallCount int        `json:"installCount"`
}

func normalizeURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("that isn't a web address. Use something like https://builds.example.com")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func isLocal(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

const callTimeout = time.Minute

func (c *client) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return c.callUntil(ctx, method, path, in, out)
}

// probe checks the address without sending the token.
func (c *client) probe(ctx context.Context) error {
	var s struct {
		SetupNeeded *bool `json:"setupNeeded"`
	}
	err := c.call(ctx, "GET", "/api/v1/session", nil, &s)
	if err == nil && s.SetupNeeded == nil {
		err = notShipBeta(c.url)
	}
	return err
}

func notShipBeta(url string) error {
	return fmt.Errorf("%s didn't answer like a ShipBeta server. Check the address", url)
}

func (c *client) callUntil(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "shipbeta-cli/"+version.String()+" ("+runtime.GOOS+")")
	// Following a redirect would turn a POST into a GET, and could hide that
	// every request sends the token over plain HTTP first.
	direct := *c.http
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := direct.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach %s: %w", c.url, reason(err))
	}
	defer res.Body.Close()
	if to, err := res.Location(); err == nil && res.StatusCode >= 300 && res.StatusCode < 400 {
		return &apiError{res.StatusCode, fmt.Sprintf("%s sends visitors on to another address. Use %s://%s instead", c.url, to.Scheme, to.Host)}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("the connection to %s was interrupted", c.url)
	}
	if res.StatusCode >= 300 {
		return problem(c.url, res.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return notShipBeta(c.url)
	}
	return nil
}

func problem(url string, status int, body []byte) error {
	var p struct {
		Detail string
		Errors []struct{ Message string }
	}
	msg := fmt.Sprintf("%s answered with status %d", url, status)
	if json.Unmarshal(body, &p) == nil && p.Detail != "" {
		msg = p.Detail
		if len(p.Errors) > 0 && p.Errors[0].Message != "" {
			msg = p.Errors[0].Message
		}
	}
	if status == http.StatusUnauthorized {
		msg = "the server refused the token. It may be wrong, expired or deleted"
	}
	return &apiError{status, msg}
}

// reason drops the URL from network errors, because upload URLs are secret.
func reason(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (c *client) apps(ctx context.Context) (out []App, err error) {
	err = c.call(ctx, "GET", "/api/v1/apps", nil, &out)
	return out, err
}

// findApp accepts an ID or a bundle ID. The same bundle ID may exist on both platforms.
func (c *client) findApp(ctx context.Context, want string) (App, error) {
	apps, err := c.apps(ctx)
	if err != nil {
		return App{}, err
	}
	var found []App
	for _, a := range apps {
		if a.ID == want {
			return a, nil
		}
		if strings.EqualFold(a.BundleID, want) {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 0:
		return App{}, fmt.Errorf("there's no app %q. Run \"shipbeta apps list\" to see them", want)
	case 1:
		return found[0], nil
	}
	return App{}, fmt.Errorf("%s exists for both iOS and Android. Use the app's ID from \"shipbeta apps list\"", want)
}

func (c *client) build(ctx context.Context, id string) (b Build, err error) {
	err = c.call(ctx, "GET", "/api/v1/builds/"+url.PathEscape(id), nil, &b)
	return b, err
}

const (
	parallel = 3
	attempts = 5
)

type part struct {
	Number int    `json:"number"`
	Size   int64  `json:"size"`
	URL    string `json:"url"`
}

// upload sends a file in parts, a few at a time, and returns the new build's ID.
func (c *client) upload(ctx context.Context, f *os.File, name string, size int64, notes string, progress func(sent int64)) (string, error) {
	var up struct {
		ID    string `json:"id"`
		Parts []part `json:"parts"`
	}
	if err := c.call(ctx, "POST", "/api/v1/uploads", map[string]any{"fileName": name, "sizeBytes": size, "notes": notes}, &up); err != nil {
		return "", err
	}
	path := "/api/v1/uploads/" + url.PathEscape(up.ID)
	etags, err := c.sendParts(ctx, f, up.Parts, progress)
	if err == nil {
		done := make([]map[string]any, len(up.Parts))
		for i, p := range up.Parts {
			done[i] = map[string]any{"number": p.Number, "etag": etags[i]}
		}
		err = c.finish(ctx, up.ID, path+"/complete", map[string]any{"parts": done})
	}
	if err != nil { // also after Ctrl-C, so the server can free the space right away
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		c.call(cleanup, "DELETE", path, nil, nil)
		return "", err
	}
	return up.ID, nil
}

const finishTimeout = 10 * time.Minute // the server may have to join a very large file

// finish completes the upload. If the answer gets lost, it finds out whether
// the server created the build, instead of failing or uploading twice.
func (c *client) finish(ctx context.Context, id, path string, body any) error {
	ctx, cancel := context.WithTimeout(ctx, finishTimeout)
	defer cancel()
	unsure := false
	for delay := time.Second; ; delay = min(delay*2, 15*time.Second) {
		err := c.callUntil(ctx, "POST", path, body, nil)
		var ae *apiError
		refused := errors.As(err, &ae) && ae.status < 500
		if err == nil || refused && !unsure {
			return err
		}
		unsure = true // from here on, "already finished" may be about our own request
		if _, berr := c.build(ctx, id); berr == nil {
			return nil
		}
		if refused && ae.status != http.StatusNotFound {
			return err
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return err
		}
	}
}

func (c *client) sendParts(ctx context.Context, f *os.File, parts []part, progress func(int64)) ([]string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	etags := make([]string, len(parts))
	offsets := make([]int64, len(parts))
	for i := 1; i < len(parts); i++ {
		offsets[i] = offsets[i-1] + parts[i-1].Size
	}
	var sent atomic.Int64
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(parallel, len(parts)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(parts) || ctx.Err() != nil {
					return
				}
				etag, err := c.sendPart(ctx, f, offsets[i], parts[i], func(n int64) { progress(sent.Add(n)) })
				if err != nil {
					cancel(err) // one failed part stops the others
					return
				}
				etags[i] = etag
			}
		})
	}
	wg.Wait()
	return etags, context.Cause(ctx)
}

func (c *client) sendPart(ctx context.Context, f *os.File, offset int64, p part, count func(int64)) (string, error) {
	for attempt := 1; ; attempt++ {
		body := &countingReader{Reader: io.NewSectionReader(f, offset, p.Size), count: count}
		etag, retry, err := c.tryPart(ctx, body, p)
		if err != nil {
			count(-body.read.Load()) // these bytes have to be sent again
		}
		if err == nil || !retry || attempt == attempts || ctx.Err() != nil {
			return etag, err
		}
		select {
		case <-time.After(time.Duration(1<<attempt) * 250 * time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

type countingReader struct {
	io.Reader
	read  atomic.Int64
	count func(int64)
}

func (r *countingReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.read.Add(int64(n))
	r.count(int64(n))
	return n, err
}

// stallTimeout is how long a part may go without any progress.
var stallTimeout = 2 * time.Minute

func (c *client) tryPart(ctx context.Context, body *countingReader, p part) (etag string, retry bool, err error) {
	stalled := errors.New("the connection stopped responding")
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(stallTimeout, func() { cancel(stalled) })
	defer timer.Stop()
	count := body.count
	body.count = func(n int64) { timer.Reset(stallTimeout); count(n) }
	defer func() {
		if err != nil && context.Cause(ctx) == stalled {
			retry, err = true, fmt.Errorf("the upload was interrupted: %w", stalled)
		}
	}()
	// No Authorization header: the URL is already signed, and may belong to
	// another company's storage service.
	req, err := http.NewRequestWithContext(ctx, "PUT", p.URL, body)
	if err != nil {
		return "", false, errors.New("the server sent an upload address that doesn't work")
	}
	req.ContentLength = p.Size
	res, err := c.http.Do(req)
	if err != nil {
		return "", true, fmt.Errorf("the upload was interrupted: %w", reason(err))
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		retry = res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusRequestTimeout
		return "", retry, fmt.Errorf("storage refused the upload with status %d", res.StatusCode)
	}
	if etag = res.Header.Get("ETag"); etag == "" {
		return "", false, errors.New("storage didn't confirm the upload")
	}
	return etag, false, nil
}

// wait returns once the server has read the build.
func (c *client) wait(outer context.Context, id string, limit time.Duration) (b Build, err error) {
	ctx, cancel := context.WithTimeout(outer, limit) // also ends a request that never gets an answer
	defer cancel()
	defer func() {
		if outer.Err() != nil {
			err = stoppedError{fmt.Sprintf("Stopped, but the build was already uploaded. Its ID is %s. Delete it in the dashboard if you don't want it.", id)}
		} else if ctx.Err() != nil {
			err = fmt.Errorf("the upload finished, but the server is still reading it after %s. The build's ID is %s", limit, id)
		}
	}()
	for delay := 300 * time.Millisecond; ; delay = min(delay*3/2, 5*time.Second) {
		b, err := c.build(ctx, id)
		var ae *apiError
		switch {
		case err == nil && b.Status == "ready":
			return b, nil
		case err == nil && b.Status == "failed":
			return b, errors.New(b.Error)
		case errors.As(err, &ae) && ae.status < 500:
			return b, err
		case ctx.Err() != nil:
			return b, ctx.Err()
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return b, ctx.Err()
		}
	}
}
