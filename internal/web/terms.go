package web

import (
	"net/http"
	"slices"
	"time"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

// termsRenew is how long an agreement opens the site before the terms are shown
// again: its term runs from the day of the agreement, so new content would
// otherwise be covered for ever less time.
const termsRenew = 365 * 24 * time.Hour

type termsPage struct {
	*content.Terms
	Version string
	Again   bool // this device agreed before: the wording changed, or it is long ago
	Read    bool // only to read again, nothing to agree to
}

func (s *Server) termsVersion() string {
	if s.profile.Terms == nil {
		return ""
	}
	return s.profile.Terms.Version(s.profile.Languages)
}

// agreed reports whether the device agreed to the current terms, if there are
// any, within the last termsRenew.
func (s *Server) agreed(h *store.Holder) bool {
	return s.profile.Terms == nil || h.Agreed == s.termsVersion() && s.store.Now().Sub(h.AgreedAt) < termsRenew
}

// readTerms shows the terms to read again.
func (s *Server) readTerms(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.profile.Terms == nil {
			s.notFound(w, r, lang)
			return
		}
		w.Header().Set("X-Robots-Tag", "noindex")
		s.renderEither(w, r, http.StatusOK, "terms", lang, "/terms", termsPage{Terms: s.profile.Terms, Read: true})
	}
}

// askTerms sends a device that carries a Pass but has not agreed to the
// current terms to them. It reports whether it did.
func (s *Server) askTerms(w http.ResponseWriter, r *http.Request, lang string) bool {
	h := s.device(r)
	if h == nil || s.agreed(h) {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	http.Redirect(w, r, "/p/"+h.Pass.Token+"?lang="+lang, http.StatusSeeOther)
	return true
}

// agreement returns what the visitor just agreed to. If they did not, it
// answers with the terms and returns nil.
func (s *Server) agreement(w http.ResponseWriter, r *http.Request, lang string) *store.Agreement {
	t, version := s.profile.Terms, s.termsVersion()
	if r.Method == http.MethodPost {
		if !s.sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return nil
		}
		// Whoever agreed to an earlier wording, on a page left open, reads the new one first.
		if r.PostFormValue("version") == version {
			return &store.Agreement{Version: version, Lang: lang, Wording: t.Plain(lang), UserAgent: r.UserAgent(),
				Place: s.geo.Place(s.clientIP(r)), KeepUntil: s.store.Now().AddDate(t.KeepYears, 0, 0)}
		}
	}
	h := s.device(r)
	// Not "no-referrer": browsers would then send the form with "Origin: null".
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, r, http.StatusOK, "terms", lang, "", termsPage{Terms: t, Version: version, Again: h != nil && h.Agreed != ""})
	return nil
}

// queryLang is the language asked for with ?lang=, or else fallback.
func (s *Server) queryLang(r *http.Request, fallback string) string {
	if l := r.URL.Query().Get("lang"); slices.Contains(s.profile.Languages, l) {
		return l
	}
	return fallback
}
