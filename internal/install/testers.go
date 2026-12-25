package install

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/access"
	"github.com/shipbeta/shipbeta/internal/auth"
	"github.com/shipbeta/shipbeta/internal/mail"
	"github.com/shipbeta/shipbeta/internal/signing"
	"github.com/shipbeta/shipbeta/internal/store"
)

const testerCookie = "shipbeta_tester"

func (h *Handler) testerRoutes(r chi.Router) {
	r.Get("/unsubscribe/{token}", h.unsubscribe)
	r.Post("/unsubscribe/{token}", h.unsubscribe)
}

func (h *Handler) cookie(name, value, path string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: path, MaxAge: int(access.CookieTTL.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(h.publicURL, "https://")}
}

func goneIfMissing(err error) error {
	if store.IsNotFound(err) {
		return errGone
	}
	return err
}

func (h *Handler) member(ctx context.Context, link store.ShareLink, tester uuid.UUID) (store.Tester, error) {
	return h.store.GroupTester(ctx, store.GroupTesterParams{OrgID: link.OrgID, GroupID: *link.GroupID, ID: tester})
}

// signedInTester returns errNoTester unless the browser belongs to someone in
// the link's group right now.
func (h *Handler) signedInTester(r *http.Request, link store.ShareLink) (store.Tester, error) {
	c, err := r.Cookie(testerCookie)
	var who access.Tester
	if err != nil || h.access.TesterCookie.Verify(c.Value, &who) != nil {
		return store.Tester{}, errNoTester
	}
	t, err := h.member(r.Context(), link, who.ID)
	if store.IsNotFound(err) {
		return t, errNoTester
	}
	return t, err
}

// arrivedFromEmail signs in someone who followed the link in an email, then
// sends them to the clean address, so the token doesn't stay in the browser.
func (h *Handler) arrivedFromEmail(w http.ResponseWriter, r *http.Request) bool {
	token := r.URL.Query().Get("t")
	if token == "" {
		return false
	}
	link, err := h.store.ActiveLinkBySlug(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		h.renderError(w, goneIfMissing(err))
		return true
	}
	var who access.Tester
	err = h.access.TesterLogin.Verify(token, &who)
	if errors.Is(err, signing.ErrExpired) && link.GroupID != nil {
		// Old emails keep working in a browser that is still signed in.
		if _, serr := h.signedInTester(r, link); serr == nil {
			http.Redirect(w, r, "/i/"+link.Slug, http.StatusSeeOther)
			return true
		} else if !errors.Is(serr, errNoTester) {
			h.renderError(w, serr)
			return true
		}
		h.render(w, http.StatusOK, pageData{SignIn: true, FormError: "That link has expired. Enter your email to get a new one."})
		return true
	}
	if err == nil && who.Link == link.ID {
		value, err := h.access.TesterCookie.Sign(access.Tester{ID: who.ID}, access.CookieTTL)
		if err != nil {
			h.renderError(w, err)
			return true
		}
		http.SetCookie(w, h.cookie(testerCookie, value, "/i/"))
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/i/"+link.Slug, http.StatusSeeOther)
	return true
}

// requestSignIn emails a sign-in link. The answer never reveals who is on the list.
func (h *Handler) requestSignIn(w http.ResponseWriter, r *http.Request) {
	link, err := h.store.ActiveLinkBySlug(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		h.renderError(w, goneIfMissing(err))
		return
	}
	if link.GroupID == nil {
		http.Redirect(w, r, "/i/"+link.Slug, http.StatusSeeOther)
		return
	}
	_, email, err := mail.ParseAddress(r.PostFormValue("email"))
	if err != nil {
		h.render(w, http.StatusUnprocessableEntity, pageData{SignIn: true, FormError: "Enter your full email address."})
		return
	}
	if !h.guesses.Allow(auth.ClientIP(r, h.ipHeader) + "|email|" + link.Slug) {
		h.render(w, http.StatusTooManyRequests, pageData{SignIn: true, FormError: "Too many attempts. Wait 15 minutes, then try again."})
		return
	}
	t, err := h.store.GroupTesterByEmail(r.Context(), store.GroupTesterByEmailParams{OrgID: link.OrgID, GroupID: *link.GroupID, Email: email})
	if err == nil && h.emails.Enabled() && h.signIns.Allow(t.ID.String()) {
		err = h.emails.SignIn(r.Context(), link, t.ID)
	}
	if err != nil && !store.IsNotFound(err) {
		h.renderError(w, err)
		return
	}
	h.render(w, http.StatusOK, pageData{Sent: true, Email: email})
}

// unsubscribe shows a button first, because mail scanners open every link.
// Mail apps with their own unsubscribe button send the POST themselves.
func (h *Handler) unsubscribe(w http.ResponseWriter, r *http.Request) {
	var who access.Unsubscribe
	if h.access.Unsubscribe.Verify(chi.URLParam(r, "token"), &who) != nil {
		h.renderError(w, errGone)
		return
	}
	d := pageData{Unsubscribe: true}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		d.Subscribed = r.PostFormValue("again") != ""
		var err error
		if d.Subscribed {
			err = h.store.OptIn(r.Context(), store.OptInParams{OrgID: who.Org, Email: who.Email})
		} else {
			err = h.store.OptOut(r.Context(), store.OptOutParams{OrgID: who.Org, Email: who.Email})
		}
		if err != nil {
			h.renderError(w, err)
			return
		}
		d.Sent = true
	}
	h.render(w, http.StatusOK, d)
}
