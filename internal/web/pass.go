package web

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"time"

	"github.com/bpfel/passcard/internal/full"
	"github.com/bpfel/passcard/internal/notify"
	"github.com/bpfel/passcard/internal/public"
	"github.com/bpfel/passcard/internal/share"
	"github.com/bpfel/passcard/internal/store"
)

// passCookie holds a device session for a Pass. SameSite=Lax so that a Pass
// link opened from an email or a QR scanner still counts as signed in.
const passCookie = "pass"

// passCookieTTL bounds how long a device stays recognised; revoking or
// expiring the Pass ends Full immediately regardless.
const passCookieTTL = 365 * 24 * time.Hour

// holder returns the Pass holder behind the request, or nil. With terms, only
// a device that agreed to their current wording counts.
func (s *Server) holder(r *http.Request) *store.Holder {
	if h := s.device(r); h != nil && s.agreed(h) {
		return h
	}
	return nil
}

// device returns the Pass this device carries, agreed to the terms or not. For
// anything in Full, use holder.
func (s *Server) device(r *http.Request) *store.Holder {
	h, err := s.store.HolderBySession(r.Context(), s.cookie(r, passCookie))
	if err != nil {
		s.log.Error("pass session", "err", err)
		return nil
	}
	return h
}

func (s *Server) record(r *http.Request, h *store.Holder, kind, detail string) {
	if err := s.store.Record(r.Context(), h, kind, r.URL.Path, detail, s.geo.Place(clientIP(r))); err != nil {
		s.log.Error("record", "err", err)
	}
	// An application Pass coming back after a while is worth knowing about.
	if kind == "view" && h.Pass.Kind == store.KindApplication && !h.Pass.LastUsedAt.IsZero() &&
		s.store.Now().Sub(h.Pass.LastUsedAt) >= notify.ReturnGap && s.notify != nil {
		s.notify.PassReturned(r.Context(), h.Pass)
	}
}

// openPass handles /p/{token}: the link inside every Pass. If the Owner has
// terms, GET shows them and POST agrees to them; until then nothing is opened,
// stored or logged.
func (s *Server) openPass(w http.ResponseWriter, r *http.Request) {
	lang := s.queryLang(r, negotiate(r.Header.Get("Accept-Language"), s.profile.Languages))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer") // never leak the token onwards
	if !s.passRate.allow("open:" + rateKey(r)) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	// Link previews (chat apps, mail scanners that say so) see the public
	// card and change nothing: they must not use up a Pass or count as a device.
	if isBot(r.UserAgent()) {
		s.count(r, "bot:pass")
		http.Redirect(w, r, "/"+lang+"/", http.StatusSeeOther)
		return
	}
	p, err := s.store.PassByToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !p.Valid(s.store.Now())) {
		s.render(w, r, http.StatusNotFound, "pass_invalid", lang, "", nil)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	h := s.device(r)
	if h != nil && h.Pass.ID != p.ID {
		h = nil
	}
	// Re-opening the link on a device that already holds this Pass changes nothing.
	if h != nil && s.agreed(h) {
		http.Redirect(w, r, "/"+lang+"/", http.StatusSeeOther)
		return
	}
	var a *store.Agreement
	if s.profile.Terms != nil {
		if a = s.agreement(w, r, lang); a == nil {
			return
		}
	}
	if h != nil { // new wording on a known device
		if err := s.store.Agree(r.Context(), h, *a); err != nil {
			s.fail(w, err)
			return
		}
		http.Redirect(w, r, "/"+lang+"/", http.StatusSeeOther)
		return
	}
	v, err := s.store.OpenPass(r.Context(), p, r.UserAgent(), s.geo.Place(clientIP(r)), a)
	if errors.Is(err, store.ErrTooMany) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.setCookie(w, passCookie, v.Session, passCookieTTL, http.SameSiteLaxMode)
	s.onPassOpened(r, v)
	http.Redirect(w, r, "/"+lang+"/", http.StatusSeeOther)
}

// onPassOpened counts and logs a Pass on a new device and notifies the Owner.
func (s *Server) onPassOpened(r *http.Request, v *store.Visit) {
	s.log.Info("pass opened", "pass", v.Pass.ID, "first_use", v.FirstUse, "devices", v.NewDevice)
	s.count(r, "pass:open")
	if s.notify != nil {
		s.notify.PassOpened(r.Context(), v, s.where(r))
	}
}

// where describes the visitor's device and rough place for a notification.
func (s *Server) where(r *http.Request) string {
	w := describeAgent(r.UserAgent())
	if p := s.geo.Place(clientIP(r)); p != "" {
		w += ", " + p
	}
	return w
}

// cvPDF serves the CV PDF to Pass holders only; others get a plain 404.
func (s *Server) cvPDF(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, pdf := s.holder(r), s.profile.CVPDFBytes[lang]
		if h == nil || len(pdf) == 0 {
			s.notFound(w, r, lang)
			return
		}
		name := s.profile.CVPDFName.In(lang)
		s.record(r, h, "download", name)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "private, no-store")
		http.ServeContent(w, r, name, s.started, bytes.NewReader(pdf))
	}
}

// photo serves the Owner's photo to Pass holders only; others get a plain 404.
func (s *Server) photo(name string, photo func() []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Cookie")
		b := photo()
		if len(b) == 0 || s.holder(r) == nil {
			s.notFound(w, r, s.pathLang(r))
			return
		}
		w.Header().Set("Cache-Control", "private, no-cache")
		http.ServeContent(w, r, name, s.started, bytes.NewReader(b))
	}
}

// fullCard is the Full Card with the Contact Card as a QR code.
type fullCard struct {
	full.Card
	QR template.HTML
}

// holderCard is the Contact Card a Pass holder gets: the same details the
// contact page shows them.
func (s *Server) holderCard() share.Contact {
	return s.contactCard(contactOpts{Mobile: true, Email: true, Work: true}, nil)
}

// contactVCF hands the Contact Card to Pass holders as a file. Phones offer to
// save it as a contact.
func (s *Server) contactVCF(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Cookie")
		h := s.holder(r)
		if h == nil {
			s.notFound(w, r, lang)
			return
		}
		s.record(r, h, "download", "contact.vcf")
		w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
		// inline: an iPhone then shows the contact at once instead of a file.
		w.Header().Set("Content-Disposition", `inline; filename="contact.vcf"`)
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write([]byte(share.VCard(s.holderCard())))
	}
}

func (s *Server) card(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Cookie")
		// ?public shows the Card as everyone else sees it.
		asPublic := r.URL.Query().Has("public")
		if !asPublic && s.askTerms(w, r, lang) {
			return
		}
		if h := s.holder(r); h != nil && !asPublic {
			s.record(r, h, "view", lang)
			qr, err := share.QRSVG(share.VCard(s.holderCard()))
			if err != nil {
				s.fail(w, err)
				return
			}
			s.renderFull(w, r, "card_full", lang, "", h, fullCard{full.NewCard(s.profile, lang, h.Pass.DisplayLabel()), template.HTML(qr)}) //nolint:gosec // built here from the profile
			return
		}
		s.render(w, r, http.StatusOK, "card", lang, "", public.NewCard(s.profile, lang))
	}
}

// cv shows the CV as a page, unless there is a PDF of it: then that is the CV.
func (s *Server) cv(lang string) http.HandlerFunc {
	return s.holdersOnly(lang, func(w http.ResponseWriter, r *http.Request, h *store.Holder) {
		if len(s.profile.CVPDFBytes[lang]) > 0 {
			http.Redirect(w, r, "/"+lang+"/cv.pdf", http.StatusSeeOther)
			return
		}
		s.record(r, h, "view", lang)
		s.renderFull(w, r, "cv_full", lang, "/cv", h, full.NewCV(s.profile, lang))
	})
}

// holdersOnly guards a page only Pass holders may see. Everyone else is sent
// to the page where they can ask for access.
func (s *Server) holdersOnly(lang string, next func(http.ResponseWriter, *http.Request, *store.Holder)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Cookie")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Robots-Tag", "noindex")
		if s.askTerms(w, r, lang) {
			return
		}
		h := s.holder(r)
		if h == nil {
			http.Redirect(w, r, "/"+lang+"/request", http.StatusSeeOther)
			return
		}
		next(w, r, h)
	}
}

func (s *Server) renderFull(w http.ResponseWriter, r *http.Request, page, lang, suffix string, h *store.Holder, body any) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	s.renderWith(w, r, http.StatusOK, page, lang, suffix, body, h.Pass.DisplayLabel())
}
