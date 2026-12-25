package install

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/skip2/go-qrcode"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/devices"
	"github.com/shipbeta/shipbeta/internal/store"
)

const deviceCookie = "shipbeta_device"

func (h *Handler) deviceRoutes(r chi.Router) {
	r.Get("/d/{slug}", h.registerPage)
	r.Get("/d/{slug}/qr.png", h.deviceQR)
	r.Get("/device/{token}/profile", h.deviceProfile)
	r.Post("/device/{token}/response", h.deviceResponse)
	r.Get("/device/{token}/done", h.deviceDone)
}

func (h *Handler) DeviceLinkURL(slug string) string { return h.publicURL + "/d/" + slug }

// knownDevice returns the registered device this browser runs on, if any.
func (h *Handler) knownDevice(r *http.Request, org uuid.UUID) (d store.Device, ok bool, err error) {
	c, err := r.Cookie(deviceCookie)
	var id access.Device
	if err != nil || h.access.DeviceCookie.Verify(c.Value, &id) != nil || id.Org != org {
		return d, false, nil
	}
	d, err = h.store.GetDevice(r.Context(), store.GetDeviceParams{OrgID: org, ID: id.ID})
	if store.IsNotFound(err) {
		return d, false, nil
	}
	return d, err == nil, err
}

// checkDevice tells people whether an Ad Hoc or Development build includes their
// iPhone, before they try to install it and get Apple's vague error.
func (h *Handler) checkDevice(r *http.Request, link store.ShareLink, b store.Build, d *pageData) error {
	device, known, err := h.knownDevice(r, link.OrgID)
	if err != nil {
		return err
	}
	if !known {
		d.Warning = "This only installs on iPhones the developer has added to it."
		return nil
	}
	d.DeviceName = devices.ModelName(device.Product)
	d.Ready, err = h.store.BuildIncludesDevice(r.Context(), store.BuildIncludesDeviceParams{OrgID: link.OrgID, BuildID: b.ID, DeviceID: device.Udid})
	if err == nil && !d.Ready {
		d.Problem = "This build doesn't include your " + d.DeviceName + " yet. The developer can see that you registered it, and has to add it and upload a new build."
	}
	return err
}

// registerForLink starts registration from an install page.
func (h *Handler) registerForLink(w http.ResponseWriter, r *http.Request) {
	link, _, t, err := h.resolve(r, chi.URLParam(r, "ticket"))
	if err != nil {
		h.renderError(w, err)
		return
	}
	org, err := h.store.GetOrganization(r.Context(), link.OrgID)
	if err != nil {
		h.renderError(w, err)
		return
	}
	e := access.Enroll{Slug: link.Slug, ForLink: true, Version: version(link), Tester: t.Tester}
	if t.Tester != nil {
		tester, err := h.member(r.Context(), link, *t.Tester)
		if err != nil {
			h.renderError(w, goneIfMissing(err))
			return
		}
		e.Name = tester.Name
		if e.Name == "" {
			e.Name, _, _ = strings.Cut(tester.Email, "@")
		}
	}
	h.register(w, r, org, e, h.LinkURL(link.Slug)+"/qr.png", h.LinkURL(link.Slug))
}

// registerPage is the organization's own registration link, for collecting
// devices before there is a build.
func (h *Handler) registerPage(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	org, err := h.store.DeviceLinkBySlug(r.Context(), slug)
	if err != nil {
		h.renderError(w, goneIfMissing(err))
		return
	}
	h.register(w, r, org, access.Enroll{Slug: slug}, h.DeviceLinkURL(slug)+"/qr.png", "")
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request, org store.Organization, e access.Enroll, qr, back string) {
	e.Challenge = rand.Text()
	token, err := h.access.Enroll.Sign(e, access.EnrollTTL)
	if err != nil {
		h.renderError(w, err)
		return
	}
	d := pageData{Register: true, Organization: org.Name, Name: e.Name, Action: "/device/" + token + "/profile", QRURL: qr, BackURL: back}
	if !strings.HasPrefix(h.publicURL, "https://") {
		d.Problem = "iPhones can only register over HTTPS, and this server isn't using it yet."
	}
	h.render(w, http.StatusOK, d)
}

// enrollment checks the token and that its link still works.
func (h *Handler) enrollment(ctx context.Context, token string) (e access.Enroll, org store.Organization, err error) {
	if h.access.Enroll.Verify(token, &e) != nil {
		return e, org, errGone
	}
	if !e.ForLink {
		org, err = h.store.DeviceLinkBySlug(ctx, e.Slug)
		return e, org, goneIfMissing(err)
	}
	link, err := h.store.ActiveLinkBySlug(ctx, e.Slug)
	if err != nil {
		return e, org, goneIfMissing(err)
	}
	if version(link) != e.Version || (link.GroupID != nil) != (e.Tester != nil) {
		return e, org, errGone
	}
	if e.Tester != nil {
		if _, err := h.member(ctx, link, *e.Tester); err != nil {
			return e, org, goneIfMissing(err)
		}
	}
	org, err = h.store.GetOrganization(ctx, link.OrgID)
	return e, org, err
}

func (h *Handler) deviceProfile(w http.ResponseWriter, r *http.Request) {
	e, org, err := h.enrollment(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		h.renderError(w, err)
		return
	}
	// The name travels in the token, because the phone's answer can't carry it.
	if name := strings.Join(strings.Fields(r.URL.Query().Get("name")), " "); name != "" {
		if rs := []rune(name); len(rs) > 50 {
			name = string(rs[:50])
		}
		e.Name = name
	}
	token, err := h.access.Enroll.Sign(e, access.EnrollTTL)
	if err != nil {
		h.renderError(w, err)
		return
	}
	profile, err := devices.Profile(h.publicURL+"/device/"+token+"/response", e.Challenge, org.Name)
	if err != nil {
		h.renderError(w, err)
		return
	}
	if h.signCert != "" {
		// An unsigned profile works too, so a certificate problem shouldn't stop testers.
		if signed, err := devices.Sign(profile, h.signCert, h.signKey); err != nil {
			h.log.Error("signing the registration profile", "err", err)
		} else {
			profile = signed
		}
	}
	w.Header().Set("Content-Type", devices.ProfileContentType)
	w.Header().Set("Content-Disposition", `attachment; filename="register.mobileconfig"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(profile)
}

// deviceResponse receives the signed answer. iOS itself sends it, without
// cookies, and then opens the address it is redirected to in Safari.
func (h *Handler) deviceResponse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, org, err := h.enrollment(ctx, chi.URLParam(r, "token"))
	if err != nil {
		h.renderError(w, err)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	var d devices.Device
	if err == nil {
		d, err = devices.Read(body, e.Challenge, h.deviceCA)
	}
	if err != nil {
		var unknown *devices.UnknownIssuerError
		if errors.As(err, &unknown) { // worth knowing if Apple ever changes its certificates
			h.log.Warn("refused a device registration", "err", err)
		}
		http.Error(w, "This isn't a valid answer from an iPhone or iPad.", http.StatusBadRequest)
		return
	}
	if e.Name == "" {
		e.Name = devices.ModelName(d.Product)
	}
	saved, err := h.store.UpsertDevice(ctx, store.UpsertDeviceParams{ID: store.NewID(), OrgID: org.ID, Udid: d.UDID, Name: e.Name, Product: d.Product, TesterID: e.Tester})
	if err != nil {
		h.renderError(w, err)
		return
	}
	done, err := h.access.Enrolled.Sign(enrolled{Device: access.Device{Org: org.ID, ID: saved.ID}, Slug: e.Slug, ForLink: e.ForLink}, 10*time.Minute)
	if err != nil {
		h.renderError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, h.publicURL+"/device/"+done+"/done", http.StatusMovedPermanently) // iOS only follows a 301 here
}

type enrolled struct {
	Device  access.Device `json:"d"`
	Slug    string        `json:"s"`
	ForLink bool          `json:"f"`
}

// deviceDone runs in Safari, so it can remember the device in a cookie.
func (h *Handler) deviceDone(w http.ResponseWriter, r *http.Request) {
	var e enrolled
	if h.access.Enrolled.Verify(chi.URLParam(r, "token"), &e) != nil {
		h.renderError(w, errGone)
		return
	}
	d, err := h.store.GetDevice(r.Context(), store.GetDeviceParams{OrgID: e.Device.Org, ID: e.Device.ID})
	if err != nil {
		h.renderError(w, goneIfMissing(err))
		return
	}
	value, err := h.access.DeviceCookie.Sign(e.Device, access.CookieTTL)
	if err != nil {
		h.renderError(w, err)
		return
	}
	http.SetCookie(w, h.cookie(deviceCookie, value, "/i/"))
	if e.ForLink { // the install page now knows this phone
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/i/"+e.Slug, http.StatusSeeOther)
		return
	}
	h.render(w, http.StatusOK, pageData{Registered: true, DeviceName: devices.ModelName(d.Product)})
}

func (h *Handler) deviceQR(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if _, err := h.store.DeviceLinkBySlug(r.Context(), slug); err != nil {
		http.NotFound(w, r)
		return
	}
	img, err := qrcode.Encode(h.DeviceLinkURL(slug), qrcode.Medium, 512)
	if err != nil {
		h.renderError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(img)
}
