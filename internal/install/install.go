// Package install serves the public pages where testers install builds.
package install

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/skip2/go-qrcode"

	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/signing"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

// ticketTTL covers someone opening the page and tapping Install a while later.
// fileTTL covers the download itself, including retries on a slow connection.
const (
	ticketTTL = time.Hour
	fileTTL   = 2 * time.Hour
)

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Parse(pageHTML))

type Handler struct {
	store     *store.Store
	files     storage.Storage
	publicURL string
	tickets   *signing.Signer
	log       *slog.Logger
}

func New(st *store.Store, files storage.Storage, publicURL string, secret []byte, log *slog.Logger) *Handler {
	return &Handler{store: st, files: files, publicURL: publicURL, tickets: signing.New(secret, "install-ticket"), log: log}
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/i/{slug}", h.page)
	r.Get("/i/{slug}/icon.png", h.icon)
	r.Get("/i/{slug}/qr.png", h.qr)
	r.Get("/i/{slug}/{ticket}/manifest.plist", h.manifest)
	r.Get("/i/{slug}/{ticket}/download", h.download)
}

func NewSlug() string { return strings.ToLower(rand.Text()[:20]) } // 100 random bits

func (h *Handler) LinkURL(slug string) string { return h.publicURL + "/i/" + slug }

type ticket struct {
	Link  uuid.UUID `json:"l"`
	Build uuid.UUID `json:"b"`
}

var errGone = errors.New("link is not available")

// resolve finds the link and its build. Every route calls it, so revoking or
// expiring a link also stops tickets that were already handed out.
func (h *Handler) resolve(ctx context.Context, slug, token string) (store.ShareLink, store.Build, error) {
	link, err := h.store.ActiveLinkBySlug(ctx, slug)
	if store.IsNotFound(err) {
		return link, store.Build{}, errGone
	} else if err != nil {
		return link, store.Build{}, err
	}
	want := link.BuildID
	if token != "" {
		var t ticket
		if err := h.tickets.Verify(token, &t); err != nil || t.Link != link.ID {
			return link, store.Build{}, errGone
		}
		want = &t.Build // the build shown on the page, even if a newer one arrived
	}
	var b store.Build
	if want != nil {
		b, err = h.store.GetBuild(ctx, store.GetBuildParams{OrgID: link.OrgID, ID: *want})
	} else {
		b, err = h.store.LatestReadyBuild(ctx, store.LatestReadyBuildParams{OrgID: link.OrgID, AppID: &link.AppID})
	}
	if store.IsNotFound(err) || err == nil && (b.Status != "ready" || b.AppID == nil || *b.AppID != link.AppID) {
		return link, b, errGone
	}
	return link, b, err
}

func (h *Handler) load(w http.ResponseWriter, r *http.Request, token string) (store.ShareLink, store.Build, store.App, bool) {
	link, b, err := h.resolve(r.Context(), chi.URLParam(r, "slug"), token)
	var app store.App
	if err == nil {
		app, err = h.store.GetApp(r.Context(), store.GetAppParams{OrgID: link.OrgID, ID: link.AppID})
	}
	if err != nil {
		status := http.StatusNotFound
		if !errors.Is(err, errGone) {
			status = http.StatusInternalServerError
			h.log.Error("loading share link", "err", err)
		}
		h.render(w, status, pageData{})
		return link, b, app, false
	}
	return link, b, app, true
}

type pageData struct {
	Found                      bool
	Name, Version, BuildNumber string
	Size, Date, MinOS, Notes   string
	IOS, HasIcon               bool
	IconURL, QRURL             string
	InstallURL                 template.URL
	Problem, Warning           string
	Nonce                      string
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	link, b, app, ok := h.load(w, r, "")
	if !ok {
		return
	}
	token, err := h.tickets.Sign(ticket{Link: link.ID, Build: b.ID}, ticketTTL)
	if err != nil {
		h.log.Error("signing ticket", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	base := h.LinkURL(link.Slug)
	d := pageData{
		Found: true, Name: b.Name, Version: b.Version, BuildNumber: b.BuildNumber, Notes: b.Notes,
		Size: humanSize(b.SizeBytes), Date: b.CreatedAt.UTC().Format("2 January 2006"),
		IOS: app.Platform == string(parser.IOS), HasIcon: b.IconKey != "",
		IconURL: base + "/icon.png?b=" + b.ID.String(), QRURL: base + "/qr.png",
	}
	if d.IOS {
		if b.MinOs != "" {
			d.MinOS = "iOS " + b.MinOs + " or later"
		}
		d.InstallURL = template.URL(ITMSLink(base + "/" + token + "/manifest.plist"))
		switch {
		case !parser.Signing(b.Signing).Installable():
			d.Problem = "This build isn't signed for installing from a link. Ask the developer to export it as Ad Hoc or Enterprise."
		case b.ProfileExpiresAt != nil && b.ProfileExpiresAt.Before(time.Now()):
			d.Problem = "This build's provisioning profile has expired. Ask the developer for a new build."
		case !strings.HasPrefix(h.publicURL, "https://"):
			d.Problem = "iPhones can only install over HTTPS, and this server isn't using it yet."
		case b.Signing != string(parser.SigningEnterprise):
			d.Warning = "This only installs on iPhones the developer has registered."
		}
	} else {
		d.MinOS = androidVersion(b.MinOs)
		d.InstallURL = template.URL(base + "/" + token + "/download")
	}
	h.render(w, http.StatusOK, d)
}

func (h *Handler) render(w http.ResponseWriter, status int, d pageData) {
	d.Nonce = rand.Text() // lets only our own script run
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Robots-Tag", "noindex")
	hd.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; script-src 'nonce-"+d.Nonce+"'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := page.Execute(w, d); err != nil {
		h.log.Error("rendering install page", "err", err)
	}
}

func (h *Handler) manifest(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "ticket")
	link, b, app, ok := h.load(w, r, token)
	if !ok {
		return
	}
	if app.Platform != string(parser.IOS) {
		http.NotFound(w, r)
		return
	}
	appURL, err := h.files.DownloadURL(r.Context(), b.StorageKey, storage.Download{
		Filename: fileName(b, "ipa"), ContentType: "application/octet-stream", TTL: fileTTL})
	m := Manifest{BundleID: app.BundleID, Version: b.Version, Title: b.Name, AppURL: appURL}
	if b.IconKey != "" {
		m.IconURL = h.LinkURL(link.Slug) + "/icon.png?b=" + b.ID.String()
	}
	var out []byte
	if err == nil {
		out, err = m.Plist()
	}
	if err != nil {
		h.log.Error("building manifest", "build", b.ID, "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(out)
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	_, b, app, ok := h.load(w, r, chi.URLParam(r, "ticket"))
	if !ok {
		return
	}
	if app.Platform != string(parser.Android) {
		http.NotFound(w, r)
		return
	}
	u, err := h.files.DownloadURL(r.Context(), b.StorageKey, storage.Download{
		Filename: fileName(b, "apk"), ContentType: "application/vnd.android.package-archive", TTL: fileTTL})
	if err != nil {
		h.log.Error("creating download URL", "build", b.ID, "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u, http.StatusFound)
}

func (h *Handler) icon(w http.ResponseWriter, r *http.Request) {
	_, b, err := h.resolve(r.Context(), chi.URLParam(r, "slug"), "")
	if err != nil || b.IconKey == "" {
		http.NotFound(w, r)
		return
	}
	rc, err := h.files.Get(r.Context(), b.IconKey)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	io.Copy(w, rc)
}

func (h *Handler) qr(w http.ResponseWriter, r *http.Request) {
	link, _, err := h.resolve(r.Context(), chi.URLParam(r, "slug"), "")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	img, err := qrcode.Encode(h.LinkURL(link.Slug), qrcode.Medium, 512)
	if err != nil {
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(img)
}

func fileName(b store.Build, ext string) string {
	return fmt.Sprintf("%s-%s-%s.%s", b.Name, b.Version, b.BuildNumber, ext)
}

func humanSize(n int64) string {
	if n < 1_000_000 {
		return fmt.Sprintf("%d KB", max(1, n/1000))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}

func androidVersion(api string) string {
	names := map[string]string{"21": "5.0", "22": "5.1", "23": "6", "24": "7.0", "25": "7.1", "26": "8.0", "27": "8.1",
		"28": "9", "29": "10", "30": "11", "31": "12", "32": "12L", "33": "13", "34": "14", "35": "15", "36": "16"}
	if v := names[api]; v != "" {
		return "Android " + v + " or later"
	}
	if api != "" {
		return "Android API " + api + " or later"
	}
	return ""
}
