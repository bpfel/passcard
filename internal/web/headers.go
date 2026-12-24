package web

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// contentSecurityPolicy allows only same-origin resources and no scripts at
// all. Pages that later need script add 'self' for script-src, never inline.
const contentSecurityPolicy = "default-src 'none'; " +
	"style-src 'self'; img-src 'self'; font-src 'self'; manifest-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin") // "no-referrer" makes Chrome send Origin: null on form posts
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		// Browsers ignore HSTS over plain HTTP, so this is harmless in local development.
		h.Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

// negotiate picks the best of the site's languages for an Accept-Language
// header, falling back to the site's first language.
func negotiate(header string, langs []string) string {
	type pref struct {
		tag string
		q   float64
		pos int
	}
	var prefs []pref
	for i, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if tag == "" {
			continue
		}
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				q = f
			}
		}
		prefs = append(prefs, pref{strings.ToLower(tag), q, i})
	}
	sort.SliceStable(prefs, func(a, b int) bool { return prefs[a].q > prefs[b].q })
	for _, p := range prefs {
		if p.q <= 0 {
			continue
		}
		primary, _, _ := strings.Cut(p.tag, "-")
		for _, l := range langs {
			if l == primary {
				return l
			}
		}
	}
	return langs[0]
}
