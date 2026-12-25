// Package install serves the public pages where testers install builds.
package install

import (
	"context"
	"crypto/rand"
	"crypto/x509"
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
	"github.com/jackc/pgx/v5"
	"github.com/skip2/go-qrcode"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/config"
	"github.com/shipbeta/shipbeta/internal/devices"
	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/signing"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

// ticketTTL covers someone opening the page and tapping Install a while later.
// fileTTL only has to cover starting the download. It is short because a storage
// URL that was already handed out keeps working after its link is turned off.
const (
	ticketTTL = time.Hour
	fileTTL   = 15 * time.Minute
	unlockTTL = 12 * time.Hour
)

const unlockCookie = "shipbeta_link"

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Parse(pageHTML))

type Handler struct {
	store     *store.Store
	files     storage.Storage
	publicURL string
	tickets   *signing.Signer
	unlocks   *signing.Signer
	access    *access.Signers
	emails    *notify.Service
	deviceCA  *x509.Certificate
	signCert  string
	signKey   string
	sourceURL string
	guesses   *auth.Limiter
	perLink   *auth.Limiter // guesses at one link from everywhere
	signIns   *auth.Limiter // sign-in emails for each address
	ipHeader  string
	log       *slog.Logger
}

func New(st *store.Store, files storage.Storage, cfg config.Config, signers *access.Signers, emails *notify.Service, log *slog.Logger) *Handler {
	h := &Handler{store: st, files: files, publicURL: cfg.PublicURL, log: log, ipHeader: cfg.ClientIPHeader,
		tickets: signing.New(cfg.SecretKey, "install-ticket"), unlocks: signing.New(cfg.SecretKey, "link-unlock"),
		access: signers, emails: emails, deviceCA: cfg.DeviceCA,
		signCert: cfg.ProfileCert, signKey: cfg.ProfileKey, sourceURL: cfg.SourceURL,
		guesses: auth.NewLimiter(10, 15*time.Minute), signIns: auth.NewLimiter(3, 15*time.Minute), perLink: auth.NewLimiter(100, 15*time.Minute)}
	if h.deviceCA == nil {
		h.deviceCA = devices.AppleCA()
	}
	return h
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/i/{slug}", h.page)
	r.Post("/i/{slug}", h.submit)
	r.Get("/i/{slug}/{ticket}/register", h.registerForLink)
	r.Get("/i/{slug}/{ticket}/icon.png", h.icon)
	r.Get("/i/{slug}/qr.png", h.qr)
	r.Get("/i/{slug}/{ticket}/manifest.plist", h.manifest)
	r.Get("/i/{slug}/{ticket}/download", h.download)
	h.testerRoutes(r)
	h.deviceRoutes(r)
}

func NewSlug() string { return strings.ToLower(rand.Text()[:20]) } // 100 random bits

func (h *Handler) LinkURL(slug string) string { return h.publicURL + "/i/" + slug }

type ticket struct {
	ID      uuid.UUID  `json:"i"` // counts each install once, however often it is retried
	Link    uuid.UUID  `json:"l"`
	Build   uuid.UUID  `json:"b"`
	Version string     `json:"v"`
	Tester  *uuid.UUID `json:"t,omitempty"`
}

type unlocked struct {
	Link    uuid.UUID `json:"l"`
	Version string    `json:"v"`
}

var (
	errGone     = errors.New("link is not available")
	errLocked   = errors.New("link needs a password")
	errNoTester = errors.New("link is only for certain testers")
)

// version changes with the password, which locks out everyone who used the old one.
func version(l store.ShareLink) string { return access.Fingerprint(l.PasswordHash) }

func (h *Handler) isUnlocked(r *http.Request, l store.ShareLink) bool {
	if l.PasswordHash == "" {
		return true
	}
	c, err := r.Cookie(unlockCookie)
	var u unlocked
	return err == nil && h.unlocks.Verify(c.Value, &u) == nil && u.Link == l.ID && u.Version == version(l)
}

// resolve finds the link and its build. Every route calls it, so turning off a
// link, letting it expire or changing its password also stops tickets that were
// already handed out. token is empty for the page itself.
func (h *Handler) resolve(r *http.Request, token string) (link store.ShareLink, b store.Build, t ticket, err error) {
	ctx := r.Context()
	link, err = h.store.ActiveLinkBySlug(ctx, chi.URLParam(r, "slug"))
	if store.IsNotFound(err) {
		return link, b, t, errGone
	} else if err != nil {
		return link, b, t, err
	}
	want := link.BuildID
	if token != "" {
		if err := h.tickets.Verify(token, &t); err != nil || t.Link != link.ID || t.Version != version(link) {
			return link, b, t, errGone
		}
		if link.GroupID != nil { // they may have been removed since the page was opened
			if t.Tester == nil {
				return link, b, t, errGone
			}
			if _, err := h.member(ctx, link, *t.Tester); err != nil {
				return link, b, t, goneIfMissing(err)
			}
		}
		want = &t.Build // the build shown on the page, even if a newer one arrived
	} else {
		if link.InstallLimit != nil && link.InstallCount >= *link.InstallLimit {
			return link, b, t, errGone
		}
		if !h.isUnlocked(r, link) {
			return link, b, t, errLocked
		}
		if link.GroupID != nil {
			tester, err := h.signedInTester(r, link)
			if err != nil {
				return link, b, t, err
			}
			t.Tester = &tester.ID
		}
	}
	if want != nil {
		b, err = h.store.GetBuild(ctx, store.GetBuildParams{OrgID: link.OrgID, ID: *want})
	} else {
		b, err = h.store.LatestReadyBuild(ctx, store.LatestReadyBuildParams{OrgID: link.OrgID, AppID: &link.AppID})
	}
	if store.IsNotFound(err) || err == nil && (b.Status != "ready" || b.AppID == nil || *b.AppID != link.AppID) {
		return link, b, t, errGone
	}
	return link, b, t, err
}

func (h *Handler) load(w http.ResponseWriter, r *http.Request, token string) (store.ShareLink, store.Build, store.App, ticket, bool) {
	link, b, t, err := h.resolve(r, token)
	var app store.App
	if err == nil {
		app, err = h.store.GetApp(r.Context(), store.GetAppParams{OrgID: link.OrgID, ID: link.AppID})
	}
	if err != nil {
		h.renderError(w, err)
		return link, b, app, t, false
	}
	return link, b, app, t, true
}

func (h *Handler) renderError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errLocked):
		h.render(w, http.StatusOK, pageData{Locked: true})
	case errors.Is(err, errNoTester):
		h.render(w, http.StatusOK, pageData{SignIn: true})
	case errors.Is(err, errGone):
		h.render(w, http.StatusNotFound, pageData{})
	default:
		h.log.Error("loading share link", "err", err)
		h.render(w, http.StatusInternalServerError, pageData{})
	}
}

// submit handles the form on the page: a password, or a tester's email address.
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	switch {
	case r.PostFormValue("token") != "":
		h.arrivedFromEmail(w, r)
	case r.PostFormValue("email") != "":
		h.requestSignIn(w, r)
	default:
		h.unlock(w, r)
	}
}

// unlock checks a link's password and remembers the answer in a cookie.
func (h *Handler) unlock(w http.ResponseWriter, r *http.Request) {
	link, _, _, err := h.resolve(r, "")
	if err != nil && !errors.Is(err, errLocked) {
		h.renderError(w, err)
		return
	}
	if errors.Is(err, errLocked) {
		key := auth.ClientIP(r, h.ipHeader) + "|" + link.Slug
		if !h.guesses.Allow(key) || !h.perLink.Allow(link.Slug) {
			h.render(w, http.StatusTooManyRequests, pageData{Locked: true, FormError: "Too many attempts. Wait 15 minutes, then try again."})
			return
		}
		ok, err := auth.CheckPassword(r.Context(), link.PasswordHash, r.PostFormValue("password"))
		if errors.Is(err, auth.ErrBusy) {
			h.render(w, http.StatusServiceUnavailable, pageData{Locked: true, FormError: "The server is busy. Try again in a moment."})
			return
		} else if err != nil {
			h.renderError(w, err)
			return
		}
		if !ok {
			h.render(w, http.StatusForbidden, pageData{Locked: true, FormError: "That password isn't right."})
			return
		}
		h.guesses.Reset(key)
		h.perLink.Undo(link.Slug) // only wrong passwords count, however many people open the link
		token, err := h.unlocks.Sign(unlocked{Link: link.ID, Version: version(link)}, unlockTTL)
		if err != nil {
			h.renderError(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: unlockCookie, Value: token, Path: "/i/" + link.Slug, MaxAge: int(unlockTTL.Seconds()),
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(h.publicURL, "https://")})
	}
	http.Redirect(w, r, "/i/"+link.Slug, http.StatusSeeOther)
}

// startInstall counts an install against the link's limit. Retrying with the
// same ticket is allowed and counted once, because phones often ask twice.
func (h *Handler) startInstall(ctx context.Context, link store.ShareLink, b store.Build, t ticket) error {
	return h.store.InTx(ctx, func(_ pgx.Tx, q *store.Queries) error {
		n, err := q.RecordInstall(ctx, store.RecordInstallParams{ID: t.ID, OrgID: link.OrgID, LinkID: link.ID, BuildID: b.ID, TesterID: t.Tester})
		if err != nil || n == 0 {
			return err
		}
		if n, err = q.CountInstall(ctx, store.CountInstallParams{OrgID: link.OrgID, ID: link.ID}); err == nil && n == 0 {
			err = errGone // the limit was reached; this also undoes the record above
		}
		return err
	})
}

type pageData struct {
	Found, Locked, SignIn      bool
	Register, Registered       bool
	Unsubscribe, Subscribed    bool
	Sent                       bool
	Organization, Email        string
	Action, BackURL            string
	RegisterURL, DeviceName    string
	Ready                      bool
	FormError                  string
	Name, Version, BuildNumber string
	Size, Date, MinOS, Notes   string
	IOS, HasIcon               bool
	IconURL, QRURL             string
	InstallURL                 template.URL
	Problem, Warning           string
	Nonce                      string
	Note, SourceURL            string
	SignedProfile              bool
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	link, b, app, t, ok := h.load(w, r, "")
	if !ok {
		return
	}
	token, err := h.tickets.Sign(ticket{ID: store.NewID(), Link: link.ID, Build: b.ID, Version: version(link), Tester: t.Tester}, ticketTTL)
	if err != nil {
		h.log.Error("signing ticket", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	org, err := h.store.GetOrganization(r.Context(), link.OrgID)
	if err != nil {
		h.renderError(w, err)
		return
	}
	base := h.LinkURL(link.Slug)
	d := pageData{
		Note:  org.InstallNote,
		Found: true, Name: b.Name, Version: b.Version, BuildNumber: b.BuildNumber, Notes: b.Notes,
		Size: humanSize(b.SizeBytes), Date: b.CreatedAt.UTC().Format("2 January 2006"),
		IOS: app.Platform == string(parser.IOS), HasIcon: b.IconKey != "",
		IconURL: base + "/" + token + "/icon.png", QRURL: base + "/qr.png",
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
			if err := h.checkDevice(r, link, b, &d); err != nil {
				h.renderError(w, err)
				return
			}
			d.RegisterURL = base + "/" + token + "/register"
		}
	} else {
		d.MinOS = androidVersion(b.MinOs)
		d.InstallURL = template.URL(base + "/" + token + "/download")
	}
	h.render(w, http.StatusOK, d)
}

func (h *Handler) render(w http.ResponseWriter, status int, d pageData) {
	d.Nonce = rand.Text() // lets only our own script run
	d.SourceURL, d.SignedProfile = h.sourceURL, h.signCert != ""
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Robots-Tag", "noindex")
	hd.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; font-src 'self'; style-src 'unsafe-inline'; script-src 'nonce-"+d.Nonce+"'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := page.Execute(w, d); err != nil {
		h.log.Error("rendering install page", "err", err)
	}
}

func (h *Handler) manifest(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "ticket")
	link, b, app, t, ok := h.load(w, r, token)
	if !ok {
		return
	}
	if app.Platform != string(parser.IOS) {
		http.NotFound(w, r)
		return
	}
	if err := h.startInstall(r.Context(), link, b, t); err != nil {
		h.renderError(w, err)
		return
	}
	appURL, err := h.files.DownloadURL(r.Context(), b.StorageKey, storage.Download{
		Filename: FileName(b, "ipa"), ContentType: "application/octet-stream", TTL: fileTTL})
	m := Manifest{BundleID: app.BundleID, Version: b.Version, Title: b.Name, AppURL: appURL}
	if b.IconKey != "" {
		m.IconURL = h.LinkURL(link.Slug) + "/" + token + "/icon.png"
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
	link, b, app, t, ok := h.load(w, r, chi.URLParam(r, "ticket"))
	if !ok {
		return
	}
	if app.Platform != string(parser.Android) {
		http.NotFound(w, r)
		return
	}
	if err := h.startInstall(r.Context(), link, b, t); err != nil {
		h.renderError(w, err)
		return
	}
	u, err := h.files.DownloadURL(r.Context(), b.StorageKey, storage.Download{
		Filename: FileName(b, "apk"), ContentType: "application/vnd.android.package-archive", TTL: fileTTL})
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
	_, b, _, err := h.resolve(r, chi.URLParam(r, "ticket"))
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
	link, err := h.store.ActiveLinkBySlug(r.Context(), chi.URLParam(r, "slug"))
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

// FileName names a downloaded build after its app and version.
func FileName(b store.Build, ext string) string {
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
