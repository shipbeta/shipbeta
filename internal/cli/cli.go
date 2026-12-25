// Package cli is the shipbeta command-line tool.
//
// The result of a command, such as an install link, goes to standard output.
// Progress, warnings and errors go to standard error, so scripts can write
// LINK=$(shipbeta upload app.ipa).
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"
)

// Version is set when a release is built.
var Version = ""

func version() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "development"
}

// Env is everything the tool takes from its surroundings.
type Env struct {
	Getenv    func(string) string
	In        io.Reader
	Out, Err  io.Writer
	HTTP      *http.Client
	ConfigDir string // empty when the system has no place for settings
	// ReadSecret asks for a hidden value. It is nil when nobody can type one.
	ReadSecret func(context.Context) (string, error)
	Progress   bool // the error output is a terminal that can redraw a line
}

func System() Env {
	dir, _ := os.UserConfigDir()
	e := Env{Getenv: os.Getenv, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, HTTP: &http.Client{},
		ConfigDir: dir, Progress: term.IsTerminal(int(os.Stderr.Fd()))}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		e.ReadSecret = func(ctx context.Context) (string, error) { return readSecret(ctx, fd) }
	}
	return e
}

// readSecret can be stopped with Ctrl-C, which ReadPassword alone would ignore.
func readSecret(ctx context.Context, fd int) (string, error) {
	defer fmt.Fprintln(os.Stderr)
	before, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	type result struct {
		text []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		done <- result{b, err}
	}()
	select {
	case r := <-done:
		return string(r.text), r.err
	case <-ctx.Done():
		term.Restore(fd, before) // shows typed text again
		return "", ctx.Err()
	}
}

const usage = `Upload app builds to ShipBeta and share them.

Usage:
  shipbeta login URL                Connect to your ShipBeta server
  shipbeta upload FILE              Upload an IPA or APK and get an install link
  shipbeta apps list                List your apps
  shipbeta builds list APP          List an app's builds
  shipbeta links create BUILD       Create an install link for a build
  shipbeta links list APP           List an app's links
  shipbeta links off LINK           Turn off a link for good
  shipbeta logout                   Forget the server and token on this computer
  shipbeta version                  Show the version of this tool

APP is a bundle ID such as com.example.app, or an app's ID.
Add --help to a command to see its options, or --json for output that scripts can read.

On a build server, set SHIPBETA_URL and SHIPBETA_TOKEN instead of using login.
`

// usageError means the command was typed wrong, rather than that it failed.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// stoppedError tells someone who pressed Ctrl-C what they left behind.
type stoppedError struct{ msg string }

func (e stoppedError) Error() string { return e.msg }

type command struct {
	usage string
	run   func(ctx context.Context, a *app, args []string) error
}

var commands = map[string]command{
	"login":        {"login URL", login},
	"logout":       {"logout", logout},
	"upload":       {"upload FILE [options]", upload},
	"apps list":    {"apps list", listApps},
	"builds list":  {"builds list APP", listBuilds},
	"links create": {"links create BUILD [options]", createLink},
	"links list":   {"links list APP", listLinks},
	"links off":    {"links off LINK", turnOffLink},
}

type app struct {
	Env
	usage string
	json  bool
}

// Run returns the exit code: 0 for success, 1 for failure, 2 for wrong usage.
func Run(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Err, usage)
		return 2
	}
	switch args[0] {
	case "help", "--help", "-h":
		fmt.Fprint(env.Out, usage)
		return 0
	case "version", "--version":
		fmt.Fprintln(env.Out, version())
		return 0
	}
	name, rest := args[0], args[1:]
	cmd, ok := commands[name]
	if !ok && len(rest) > 0 {
		name, rest = name+" "+rest[0], rest[1:]
		cmd, ok = commands[name]
	}
	if !ok {
		fmt.Fprintf(env.Err, "There's no command \"%s\". Run \"shipbeta help\" to see them all.\n", clean(strings.Join(args, " ")))
		return 2
	}
	err := cmd.run(ctx, &app{Env: env, usage: cmd.usage}, rest)
	var ue usageError
	switch {
	case err == nil || errors.Is(err, flag.ErrHelp):
		return 0
	case ctx.Err() != nil:
		msg := "Stopped."
		if se := (stoppedError{}); errors.As(err, &se) {
			msg = se.msg
		}
		fmt.Fprintln(env.Err, msg)
		return 130
	case errors.As(err, &ue):
		fmt.Fprintf(env.Err, "%s\nUsage: shipbeta %s\n", ue.msg, cmd.usage)
		return 2
	default:
		fmt.Fprintln(env.Err, "Error: "+clean(err.Error()))
		return 1
	}
}

// parse reads options placed before or after the arguments, and checks that
// there are exactly as many arguments as names.
func (a *app) parse(fs *flag.FlagSet, args []string, names ...string) ([]string, error) {
	fs.SetOutput(io.Discard)
	fs.BoolVar(&a.json, "json", false, "print JSON")
	var values []string
	for {
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(a.Out, "Usage: shipbeta %s\n\nOptions:\n", a.usage)
			fs.SetOutput(a.Out)
			fs.PrintDefaults()
			return nil, flag.ErrHelp
		} else if err != nil {
			return nil, usageError{"Unknown or incomplete option: " + clean(err.Error()) + "."}
		}
		if fs.NArg() == 0 {
			break
		}
		values = append(values, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(values) < len(names) {
		return nil, usageError{"Missing " + names[len(values)] + "."}
	}
	if len(values) > len(names) {
		return nil, usageError{fmt.Sprintf("Unexpected %q.", clean(values[len(names)]))}
	}
	return values, nil
}

func (a *app) flags() *flag.FlagSet { return flag.NewFlagSet("shipbeta", flag.ContinueOnError) }

func (a *app) say(format string, args ...any) { fmt.Fprintf(a.Err, format+"\n", args...) }

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *app) table(header string, rows [][]string) error {
	w := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, header)
	for _, r := range rows {
		for i := range r {
			r[i] = clean(r[i])
		}
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

// clean stops text from other people from controlling the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r < 0xa0 {
			return ' '
		}
		return r
	}, s)
}

type settings struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func (a *app) configFile() (string, error) {
	if a.ConfigDir == "" { // never fall back to the current folder, which may be shared
		return "", errors.New("this system has no settings folder. Set HOME, or use SHIPBETA_URL and SHIPBETA_TOKEN instead of login")
	}
	return filepath.Join(a.ConfigDir, "shipbeta", "config.json"), nil
}

func (a *app) saved() (settings, error) {
	var s settings
	file, err := a.configFile()
	if err != nil {
		return s, err
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is damaged. Run \"shipbeta login\" again", file)
	}
	return s, nil
}

// connect uses the environment first, then what login saved. A saved token is
// only ever sent to the server it was saved for.
func (a *app) connect() (*client, error) {
	url, token := a.Getenv("SHIPBETA_URL"), strings.TrimSpace(a.Getenv("SHIPBETA_TOKEN"))
	if url != "" {
		var err error
		if url, err = normalizeURL(url); err != nil {
			return nil, fmt.Errorf("SHIPBETA_URL: %w", err)
		}
	}
	if url == "" || token == "" {
		s, err := a.saved()
		if err != nil {
			return nil, err
		}
		switch {
		case url == "" && token == "":
			url, token = s.URL, s.Token
		case url == "":
			return nil, errors.New("SHIPBETA_TOKEN is set but SHIPBETA_URL isn't. Set both")
		case s.URL == url:
			token = s.Token
		default:
			return nil, errors.New("SHIPBETA_URL is set but SHIPBETA_TOKEN isn't. Set both")
		}
	}
	if url == "" || token == "" {
		return nil, errors.New("not connected yet. Run \"shipbeta login URL\", or set SHIPBETA_URL and SHIPBETA_TOKEN")
	}
	return &client{http: a.HTTP, url: url, token: token}, nil
}

func login(ctx context.Context, a *app, args []string) error {
	values, err := a.parse(a.flags(), args, "the address of your server")
	if err != nil {
		return err
	}
	url, err := normalizeURL(values[0])
	if err != nil {
		return err
	}
	file, err := a.configFile()
	if err != nil {
		return err
	}
	if err := (&client{http: a.HTTP, url: url}).probe(ctx); err != nil { // before asking for a secret
		return err
	}
	if strings.HasPrefix(url, "http://") && !isLocal(url) {
		a.say("Warning: this address isn't HTTPS, so others on the network could read your token.")
	}
	var token string
	if a.ReadSecret != nil {
		a.say("Create a token at %s/tokens, then paste it here. It stays hidden.", url)
		fmt.Fprint(a.Err, "Token: ")
		token, err = a.ReadSecret(ctx)
	} else {
		var b []byte
		b, err = io.ReadAll(io.LimitReader(a.In, 4096))
		token = string(b)
	}
	if err != nil {
		return err
	}
	if token = strings.TrimSpace(token); token == "" {
		return errors.New("no token was given")
	}
	c := &client{http: a.HTTP, url: url, token: token}
	apps, err := c.apps(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(settings{URL: url, Token: token})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	// Written to a new file and renamed, so it is never readable by others.
	tmp, err := os.CreateTemp(filepath.Dir(file), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		return err
	}
	a.say("Connected to %s, which has %s.", url, plural(len(apps), "app"))
	return nil
}

func logout(_ context.Context, a *app, args []string) error {
	if _, err := a.parse(a.flags(), args); err != nil {
		return err
	}
	file, err := a.configFile()
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	a.say("Forgotten. The token still works until you delete it on the API tokens page.")
	return nil
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func size(n int64) string {
	if n < 1_000_000 {
		return fmt.Sprintf("%d KB", max(1, n/1000))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}

func date(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }
