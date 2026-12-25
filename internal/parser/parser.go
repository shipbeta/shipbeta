// Package parser reads metadata from IPA and APK files.
//
// Uploads are untrusted. Nothing is extracted to disk, every read is bounded,
// and a panic in a decoding library becomes an ordinary error.
package parser

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

type Platform string

const (
	IOS     Platform = "ios"
	Android Platform = "android"
)

// Signing describes how an iOS build may be installed.
type Signing string

const (
	SigningAdHoc       Signing = "ad_hoc"
	SigningDevelopment Signing = "development"
	SigningEnterprise  Signing = "enterprise"
	SigningAppStore    Signing = "app_store" // can't be installed from a link
	SigningNone        Signing = "none"      // no provisioning profile
)

// Installable reports whether iOS will install a build signed this way.
func (s Signing) Installable() bool {
	return s == SigningAdHoc || s == SigningDevelopment || s == SigningEnterprise
}

// InstallProblem explains to developers why phones will refuse a build, or
// returns "". signing is empty for Android.
func InstallProblem(signing string, profileExpires *time.Time, now time.Time) string {
	switch {
	case signing == string(SigningAppStore):
		return "Signed for the App Store, so it can't be installed from a link. Export it as Ad Hoc or Release Testing."
	case signing == string(SigningNone):
		return "Not signed, so iPhones won't install it."
	case profileExpires != nil && profileExpires.Before(now):
		return "Its provisioning profile has expired. Export the app again."
	}
	return ""
}

type Info struct {
	Platform    Platform
	BundleID    string
	Name        string
	Version     string // user-facing, such as 1.4.0
	BuildNumber string
	MinOS       string
	IconPNG     []byte // nil when no usable icon was found

	// iOS only
	Signing        Signing
	TeamName       string
	ProfileExpires time.Time
	DeviceIDs      []string // devices an ad hoc or development build is limited to

	// Android only
	Debuggable bool
}

// Error is safe to show to the person who uploaded the file.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func userErr(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

const (
	maxEntries   = 200_000
	maxEntrySize = 64 << 20 // for any single file read into memory
	parseTimeout = 30 * time.Second
	maxDevices   = 2000 // Apple allows 100 of each kind a year
)

// ParseFile detects the platform from the contents, not the file name.
func ParseFile(ctx context.Context, name string) (Info, error) {
	f, err := os.Open(name)
	if err != nil {
		return Info{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return Info{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, parseTimeout)
	defer cancel()

	type result struct {
		info Info
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer f.Close()
		info, err := Parse(f, fi.Size())
		done <- result{info, err}
	}()
	select {
	case r := <-done:
		return r.info, r.err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Info{}, userErr("This file took too long to read.")
		}
		return Info{}, ctx.Err()
	}
}

func Parse(r io.ReaderAt, size int64) (info Info, err error) {
	defer func() {
		if p := recover(); p != nil {
			info, err = Info{}, userErr("This file is damaged and could not be read.")
		}
	}()
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Info{}, userErr("This isn't a valid IPA or APK file.")
	}
	if len(zr.File) > maxEntries {
		return Info{}, userErr("This file contains too many entries.")
	}
	a := &archive{files: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		if _, dup := a.files[f.Name]; !dup {
			a.files[f.Name] = f
		}
	}
	if appDir := findAppDir(a); appDir != "" {
		return parseIPA(a, appDir)
	}
	if a.has("AndroidManifest.xml") {
		return parseAPK(a)
	}
	if a.has("BundleConfig.pb") {
		return Info{}, userErr("This is an Android App Bundle (AAB), which phones can't install directly. Upload an APK instead.")
	}
	return Info{}, userErr("This isn't a valid IPA or APK file.")
}

type archive struct{ files map[string]*zip.File }

func (a *archive) has(name string) bool { return a.files[name] != nil }

var errMissing = errors.New("entry not found")

func (a *archive) read(name string) ([]byte, error) {
	f := a.files[name]
	if f == nil {
		return nil, errMissing
	}
	if f.UncompressedSize64 > maxEntrySize {
		return nil, userErr("%s inside this file is too large.", path.Base(name))
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	// The declared size comes from the uploader, so also bound the real one.
	b, err := io.ReadAll(io.LimitReader(rc, maxEntrySize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxEntrySize {
		return nil, userErr("%s inside this file is too large.", path.Base(name))
	}
	return b, nil
}

// clean makes uploader-controlled text safe to store and display.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\u202e' || r == '\ufffd' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if rs := []rune(s); len(rs) > 200 {
		s = string(rs[:200])
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = clean(v); v != "" {
			return v
		}
	}
	return ""
}
