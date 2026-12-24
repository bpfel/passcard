package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/bpfel/passcard/internal/config"
	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	return newTestSite(t).Handler()
}

func newTestSite(t *testing.T) *Server {
	t.Helper()
	p, err := content.Load("../../example/content")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenFile(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	base, _ := config.ParseBaseURL("https://card.example.org")
	cfg := &config.Config{BaseURL: base, Dev: true}
	s, err := New(Deps{Profile: p, Config: cfg, Store: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, h http.Handler, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("User-Agent", testUA)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var publicPaths = []string{"/en/", "/de/"}

func TestPagesRender(t *testing.T) {
	s := newTestSite(t)
	pub, h := s.Handler(), asHolder(t, s)
	want := map[string][]string{
		"/en/":   {"Jane Doe", "Lead Systems Engineer", "Sep 2019 – today", `href="/de/"`, `aria-label="GitHub"`, `aria-label="LinkedIn"`},
		"/de/":   {"Leitende Systemingenieurin bei Example Corp", "Sept. 2019 – heute", `lang="de"`},
		"/en/cv": {"Experience", "Apr 2023 – today", "Sep 2019 – Mar 2023", "Modelled and tuned", "2017 – 2019"},
		"/de/cv": {"Berufserfahrung", "Sept. 2019 – März 2023", `href="/en/cv"`},
	}
	for path, needles := range want {
		site := pub
		if strings.HasSuffix(path, "/cv") {
			site = h
		}
		rec := get(t, site, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		body := rec.Body.String()
		for _, n := range needles {
			if !strings.Contains(body, n) {
				t.Errorf("%s: missing %q", path, n)
			}
		}
	}
}

// Full-only content must never appear on a Public page.
func TestPublicNeverShowsFullOnly(t *testing.T) {
	h := newTestServer(t)
	for _, path := range append(publicPaths, "/nope", "/xx/") {
		body := get(t, h, path).Body.String()
		for _, secret := range []string{"FULL-ONLY", "jane@example.org", "79 000 00 00", "/cv.pdf", "Example Street"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s leaks Full-only content %q", path, secret)
			}
		}
	}
}

// No page may load anything from another origin or run any script.
func TestNoThirdPartyOrScript(t *testing.T) {
	h := newTestServer(t)
	srcAttr := regexp.MustCompile(`(?i)\s(?:src|srcset|data|poster)\s*=\s*"([^"]*)"`)
	linkHref := regexp.MustCompile(`(?i)<link[^>]*href\s*=\s*"([^"]*)"`)
	for _, path := range publicPaths {
		body := get(t, h, path).Body.String()
		if strings.Contains(strings.ToLower(body), "<script") {
			t.Errorf("%s contains a script tag", path)
		}
		for _, re := range []*regexp.Regexp{srcAttr, linkHref} {
			for _, m := range re.FindAllStringSubmatch(body, -1) {
				if !strings.HasPrefix(m[1], "/") || strings.HasPrefix(m[1], "//") {
					t.Errorf("%s loads a non-local resource: %q", path, m[1])
				}
			}
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestServer(t)
	rec := get(t, h, "/en/")
	csp := rec.Header().Get("Content-Security-Policy")
	for _, must := range []string{"default-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, must) {
			t.Errorf("CSP %q lacks %q", csp, must)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "script-src") {
		t.Errorf("page CSP must not allow scripts or inline code: %q", csp)
	}
	for k, v := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "same-origin",
		"X-Frame-Options":        "DENY",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestAvatarIsInert(t *testing.T) {
	rec := get(t, newTestServer(t), "/avatar.svg")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("avatar: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("avatar CSP lacks sandbox: %q", csp)
	}
}

func TestRootNegotiatesLanguage(t *testing.T) {
	h := newTestServer(t)
	cases := map[string]string{
		"":                          "/en/",
		"de-CH,de;q=0.9,en;q=0.8":   "/de/",
		"fr-CH, fr;q=0.9, de;q=0.5": "/de/",
		"en-GB,en;q=0.9":            "/en/",
		"de;q=0, en;q=0.1":          "/en/",
		"it":                        "/en/",
		"de;q=0.4, en;q=0.6":        "/en/",
		"garbage;;;,,,q=":           "/en/",
	}
	for header, want := range cases {
		rec := get(t, h, "/", "Accept-Language", header)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
			t.Errorf("Accept-Language %q: %d → %q, want %q", header, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}

func TestNotFound(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/xx/", "/en/nope", "/static/missing.css"} {
		if rec := get(t, h, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
	// Dot-dot paths are cleaned and redirected by the router, never served.
	if rec := get(t, h, "/../etc/passwd"); rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/etc/passwd" {
		t.Errorf("/../etc/passwd: %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(t, h, "/static/style.css"); rec.Code != http.StatusOK {
		t.Errorf("style.css: %d", rec.Code)
	}
}

func TestOnlyGet(t *testing.T) {
	h := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/en/", strings.NewReader("x"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Errorf("POST /en/ should not succeed, got %d", rec.Code)
	}
}

func TestCVEntryLink(t *testing.T) {
	h := asHolder(t, newTestSite(t))
	body := get(t, h, "/en/cv").Body.String()
	if !strings.Contains(body, `<a href="https://example.org/pump-simulator" rel="noopener">Pump simulator</a>`) {
		t.Error("CV entry url not linked")
	}
}

// Without a Pass, the CV and the game lead to the access request form.
func TestHoldersOnlyPages(t *testing.T) {
	s := newTestSite(t)
	h, holder := s.Handler(), asHolder(t, s)
	for _, path := range []string{"/en/cv", "/en/play", "/en/play/desk", "/en/play/nope", "/en/achievements?s=1.0"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/en/request" || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("%s without a Pass: %d %v", path, rec.Code, rec.Header())
		}
		if path != "/en/play/nope" {
			if rec := get(t, holder, path); rec.Code != http.StatusOK {
				t.Errorf("%s with a Pass: %d", path, rec.Code)
			}
		}
	}
	if rec := get(t, h, "/game/art/desk.svg"); rec.Code != http.StatusNotFound {
		t.Errorf("game art without a Pass: %d", rec.Code)
	}
	card := get(t, h, "/en/").Body.String()
	for _, link := range []string{`href="/en/cv"`, `href="/en/play"`} {
		if strings.Contains(card, link) {
			t.Errorf("public card links to %s", link)
		}
	}
}

func TestNotFoundLanguage(t *testing.T) {
	h := newTestServer(t)
	for _, c := range []struct{ path, accept, want string }{
		{"/de/nope", "en", "Verirrt?"},
		{"/en/nope", "de", "Lost?"},
		{"/nope", "de-CH", "Verirrt?"},
	} {
		rec := get(t, h, c.path, "Accept-Language", c.accept)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: %d, lacks %q", c.path, rec.Code, c.want)
		}
	}
	if !strings.Contains(get(t, h, "/de/nope").Body.String(), `href="/en/nope"`) {
		t.Error("language switch leaves the page")
	}
}

func TestEveryFlagIsDrawn(t *testing.T) {
	for _, f := range content.Flags {
		if flagArt[f] == "" {
			t.Errorf("no art for flag %q", f)
		}
	}
}
