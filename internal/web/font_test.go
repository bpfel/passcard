package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// Every page may load the site's own fonts, and each font in the stylesheet exists.
func TestFontsLoadEverywhere(t *testing.T) {
	s := newTestSite(t)
	h, auth := s.Handler(), signedIn(t, s)
	for _, path := range []string{"/en/", "/en/request", "/en/contact", "/owner/login", "/owner/"} {
		csp := do(t, h, "GET", path, nil, auth).Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "font-src 'self'") {
			t.Errorf("%s blocks fonts: %s", path, csp)
		}
	}
	urls := regexp.MustCompile(`url\((plex-[^)]+)\)`).FindAllStringSubmatch(get(t, h, "/static/style.css").Body.String(), -1)
	if len(urls) != 5 {
		t.Fatalf("%d fonts in the stylesheet", len(urls))
	}
	for _, u := range urls {
		if rec := get(t, h, "/static/"+u[1]); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "font/woff2" {
			t.Errorf("%s: %d %s", u[1], rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}
