package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// linkOptions are shared by "upload" and "links create".
type linkOptions struct {
	latest                  bool
	name, password, expires string
	limit                   int
	given                   func(name string) bool
}

func (o *linkOptions) add(fs *flag.FlagSet) {
	fs.BoolVar(&o.latest, "latest", false, "the link always installs the app's newest build")
	fs.StringVar(&o.name, "label", "", "a `name` for the link that only your team sees")
	fs.StringVar(&o.password, "password", "", "ask for this `password`. SHIPBETA_LINK_PASSWORD keeps it out of logs")
	fs.StringVar(&o.expires, "expires", "", "stop working after a `time` such as 12h, 7d or 2027-01-31")
	fs.IntVar(&o.limit, "limit", 0, "stop after this `number` of installs")
	o.given = func(name string) (found bool) {
		fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
		return found
	}
}

// body checks the options, so mistakes show up before a long upload.
func (o linkOptions) body(a *app, now time.Time) (map[string]any, error) {
	b := map[string]any{"latest": o.latest, "name": o.name}
	// An option that was given but is empty usually comes from a variable that
	// isn't set. Ignoring it would share the build without its protection.
	if o.given("password") && o.password == "" {
		return nil, usageError{"The password is empty."}
	}
	if o.password == "" {
		o.password = a.Getenv("SHIPBETA_LINK_PASSWORD")
	}
	if o.password != "" {
		if len(o.password) < 8 {
			return nil, usageError{"Use a password with at least 8 characters."}
		} else if utf8.RuneCountInString(o.password) > 100 {
			return nil, usageError{"Use a password with at most 100 characters."}
		}
		b["password"] = o.password
	}
	if utf8.RuneCountInString(o.name) > 100 {
		return nil, usageError{"Use a label with at most 100 characters."}
	}
	if o.given("limit") {
		if o.limit < 1 || o.limit > 1_000_000 {
			return nil, usageError{"--limit has to be between 1 and 1000000."}
		}
		b["installLimit"] = o.limit
	}
	if o.given("expires") {
		t, err := parseExpiry(o.expires, now)
		if err != nil {
			return nil, err
		}
		b["expiresAt"] = t
	}
	return b, nil
}

func parseExpiry(s string, now time.Time) (time.Time, error) {
	bad := usageError{fmt.Sprintf("--expires doesn't understand %q. Use 12h, 7d or 2027-01-31.", clean(s))}
	var t time.Time
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 || n > 36500 {
			return t, bad
		}
		t = now.AddDate(0, 0, n)
	} else if d, err := time.ParseDuration(s); err == nil {
		t = now.Add(d)
	} else if day, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		t = day.AddDate(0, 0, 1).Add(-time.Second) // through the end of that day
	} else {
		return t, bad
	}
	if !t.After(now) {
		return t, usageError{"--expires has to be in the future."}
	}
	return t, nil
}

func upload(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	var o linkOptions
	o.add(fs)
	notes := fs.String("notes", "", "what changed, shown to testers")
	notesFile := fs.String("notes-file", "", "read the notes from a `file`")
	noLink := fs.Bool("no-link", false, "only upload, and print the build's ID")
	limit := fs.Duration("timeout", 10*time.Minute, "how long to wait for the server to read the build")
	values, err := a.parse(fs, args, "the file to upload")
	if err != nil {
		return err
	}
	body, err := o.body(a, time.Now())
	if err != nil {
		return err
	}
	if *notesFile != "" {
		if *notes != "" {
			return usageError{"Use either --notes or --notes-file."}
		}
		b, err := os.ReadFile(*notesFile)
		if err != nil {
			return err
		}
		*notes = strings.TrimSpace(string(b))
	}
	if r := []rune(*notes); len(r) > 10_000 {
		*notes = string(r[:9_999]) + "…"
	}
	path := values[0]
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".ipa" && ext != ".apk" {
		if ext == ".aab" {
			return errors.New("phones can't install an AAB directly. Upload an APK instead")
		}
		return errors.New("choose an IPA or APK file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return fmt.Errorf("%s is empty or isn't a file", path)
	}
	c, err := a.connect()
	if err != nil {
		return err
	}

	name := filepath.Base(path)
	id, err := c.upload(ctx, f, name, fi.Size(), *notes, a.progress(name, fi.Size()))
	if err != nil {
		return err
	}
	b, err := c.wait(ctx, id, *limit)
	if err != nil {
		return err
	}
	a.say("%s %s is ready.", clean(b.Name), clean(b.label()))
	if b.InstallProblem != "" {
		a.say("Warning: %s", clean(b.InstallProblem))
	}
	if *noLink {
		if a.json {
			return a.printJSON(map[string]any{"build": b})
		}
		fmt.Fprintln(a.Out, clean(b.ID))
		return nil
	}
	l, err := c.createLink(ctx, b.ID, body)
	if err != nil {
		return fmt.Errorf("the build %s was uploaded, but creating the link failed: %w", b.ID, err)
	}
	if a.json {
		return a.printJSON(map[string]any{"build": b, "link": l})
	}
	fmt.Fprintln(a.Out, l.URL)
	return nil
}

// progress redraws one line in a terminal, and prints a single line elsewhere.
func (a *app) progress(name string, total int64) func(int64) {
	what := fmt.Sprintf("Uploading %s (%s)", clean(name), size(total))
	if !a.Progress {
		a.say("%s", what)
		return func(int64) {}
	}
	fmt.Fprintf(a.Err, "%s", what)
	var mu sync.Mutex
	last := int64(-1)
	return func(sent int64) {
		mu.Lock()
		defer mu.Unlock()
		percent := sent * 100 / total
		if percent <= last {
			return // nothing new to show, or a part is being sent again
		}
		last = percent
		fmt.Fprintf(a.Err, "\r%s %d%%", what, percent)
		if percent == 100 {
			fmt.Fprintln(a.Err)
		}
	}
}

func (c *client) createLink(ctx context.Context, build string, body map[string]any) (l Link, err error) {
	body["buildId"] = build
	if err = c.call(ctx, "POST", "/api/v1/links", body, &l); err != nil {
		return l, err
	}
	// The link is printed as it is, so it must really be one.
	if u, err := url.Parse(l.URL); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || clean(l.URL) != l.URL {
		return l, errors.New("the server answered with something that isn't a link")
	}
	return l, nil
}

func createLink(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	var o linkOptions
	o.add(fs)
	values, err := a.parse(fs, args, "the build's ID")
	if err != nil {
		return err
	}
	body, err := o.body(a, time.Now())
	if err != nil {
		return err
	}
	c, err := a.connect()
	if err != nil {
		return err
	}
	l, err := c.createLink(ctx, values[0], body)
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(l)
	}
	fmt.Fprintln(a.Out, l.URL)
	return nil
}

func listApps(ctx context.Context, a *app, args []string) error {
	if _, err := a.parse(a.flags(), args); err != nil {
		return err
	}
	c, err := a.connect()
	if err != nil {
		return err
	}
	apps, err := c.apps(ctx)
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(apps)
	}
	if len(apps) == 0 {
		a.say("No apps yet. Upload one with \"shipbeta upload FILE\".")
		return nil
	}
	rows := make([][]string, len(apps))
	for i, p := range apps {
		latest := "-"
		if p.LatestBuild != nil {
			latest = p.LatestBuild.label()
		}
		rows[i] = []string{p.Name, p.Platform, p.BundleID, latest, p.ID}
	}
	return a.table("NAME\tPLATFORM\tBUNDLE ID\tLATEST\tID", rows)
}

func listBuilds(ctx context.Context, a *app, args []string) error {
	values, err := a.parse(a.flags(), args, "the app")
	if err != nil {
		return err
	}
	c, err := a.connect()
	if err != nil {
		return err
	}
	p, err := c.findApp(ctx, values[0])
	if err != nil {
		return err
	}
	builds := []Build{}
	for query := ""; ; {
		var page struct {
			Builds     []Build `json:"builds"`
			NextBefore string  `json:"nextBefore"`
		}
		if err := c.call(ctx, "GET", "/api/v1/apps/"+url.PathEscape(p.ID)+"/builds"+query, nil, &page); err != nil {
			return err
		}
		builds = append(builds, page.Builds...)
		if page.NextBefore == "" || len(page.Builds) == 0 {
			break
		}
		query = "?before=" + url.QueryEscape(page.NextBefore)
	}
	if a.json {
		return a.printJSON(builds)
	}
	rows := make([][]string, len(builds))
	for i, b := range builds {
		rows[i] = []string{b.label(), date(b.CreatedAt), size(b.SizeBytes), strconv.Itoa(b.InstallCount), b.ID}
	}
	return a.table("VERSION\tUPLOADED\tSIZE\tINSTALLS\tID", rows)
}

func listLinks(ctx context.Context, a *app, args []string) error {
	values, err := a.parse(a.flags(), args, "the app")
	if err != nil {
		return err
	}
	c, err := a.connect()
	if err != nil {
		return err
	}
	p, err := c.findApp(ctx, values[0])
	if err != nil {
		return err
	}
	var links []Link
	if err := c.call(ctx, "GET", "/api/v1/apps/"+url.PathEscape(p.ID)+"/links", nil, &links); err != nil {
		return err
	}
	if a.json {
		return a.printJSON(links)
	}
	rows := make([][]string, len(links))
	for i, l := range links {
		label := l.Name
		if label == "" {
			label = "-"
		}
		rows[i] = []string{label, strings.ReplaceAll(l.Status, "_", " "), strconv.Itoa(l.InstallCount), l.URL, l.ID}
	}
	return a.table("LABEL\tSTATUS\tINSTALLS\tURL\tID", rows)
}

func turnOffLink(ctx context.Context, a *app, args []string) error {
	values, err := a.parse(a.flags(), args, "the link's ID")
	if err != nil {
		return err
	}
	c, err := a.connect()
	if err != nil {
		return err
	}
	if err := c.call(ctx, "DELETE", "/api/v1/links/"+url.PathEscape(values[0]), nil, nil); err != nil {
		return err
	}
	a.say("The link is turned off.")
	return nil
}
