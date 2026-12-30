package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// signedIn returns a request decorator carrying a valid Owner session.
func signedIn(t *testing.T, s *Server) func(*http.Request) {
	t.Helper()
	tok, err := s.store.NewOwnerSession(context.Background(), []byte("key"), "test")
	if err != nil {
		t.Fatal(err)
	}
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: s.cookieName(ownerCookie), Value: tok})
	}
}

func do(t *testing.T, h http.Handler, method, path string, body url.Values, decorate ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", "https://card.example.org")
	}
	req.Header.Set("User-Agent", testUA)
	for _, d := range decorate {
		d(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestOwnerNeedsSignIn(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	// No Owner yet: home goes to setup.
	if rec := do(t, h, "GET", "/owner/", nil); rec.Header().Get("Location") != "/owner/setup" {
		t.Errorf("fresh install: %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/owner/share", "/owner/share/contact?m=1", "/owner/share/link", "/owner/passkeys", "/owner/codes"} {
		rec := do(t, h, "GET", p, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/owner/login" {
			t.Errorf("%s without session: %d → %q", p, rec.Code, rec.Header().Get("Location"))
		}
		if strings.Contains(rec.Body.String(), "41 79 000") {
			t.Errorf("%s leaks contact data without session", p)
		}
	}
	if rec := do(t, h, "POST", "/owner/passkeys/codes", url.Values{}); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST without session: %d", rec.Code)
	}
}

func TestOwnerCSRF(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	req := httptest.NewRequest("POST", "/owner/passkeys/codes", strings.NewReader(""))
	req.Header.Set("Origin", "https://evil.example")
	signedIn(t, s)(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST: %d", rec.Code)
	}
	for _, p := range []string{"/owner/api/login/begin", "/owner/api/register/begin", "/owner/setup"} {
		req := httptest.NewRequest("POST", p, strings.NewReader("{}"))
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code < 400 {
			t.Errorf("%s cross-origin: %d", p, rec.Code)
		}
	}
}

func TestSetupAndEnrolment(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	// Registering without a grant is refused.
	if rec := do(t, h, "POST", "/owner/api/register/begin", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("register without grant: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/owner/setup", url.Values{"code": {"wrong"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong setup code: %d", rec.Code)
	}
	code, _ := s.store.SetupCode(context.Background())
	rec := do(t, h, "POST", "/owner/setup", url.Values{"code": {strings.ToUpper(code)}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("setup code: %d %s", rec.Code, rec.Body)
	}
	var grant *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == s.cookieName(enrollCookie) {
			grant = c
		}
	}
	if grant == nil || !grant.HttpOnly || !grant.Secure || grant.SameSite != http.SameSiteStrictMode {
		t.Fatalf("enrol cookie missing or weak: %+v", grant)
	}
	rec = do(t, h, "POST", "/owner/api/register/begin", nil, func(r *http.Request) { r.AddCookie(grant) })
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"challenge"`) || !strings.Contains(rec.Body.String(), `"card.example.org"`) {
		t.Fatalf("register begin: %d %s", rec.Code, rec.Body)
	}
}

func TestSetupRateLimited(t *testing.T) {
	h := newTestServer(t)
	limited := false
	for i := 0; i < 15; i++ {
		if do(t, h, "POST", "/owner/setup", url.Values{"code": {"x"}}).Code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Error("setup code guessing is not rate-limited")
	}
}

func TestShareContact(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	auth := signedIn(t, s)
	rec := do(t, h, "GET", "/owner/share/contact?m=1&e=0&w=1", nil, auth)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("contact: %d", rec.Code)
	}
	for _, want := range []string{"<svg", "Mobile &#43;41 79 000 00 00", "Lead Systems Engineer, Example Corp", "https://card.example.org/", `data-remember-share="/owner/share/contact?m=1&amp;e=0&amp;w=1&amp;p=0"`} {
		if !strings.Contains(body, want) {
			t.Errorf("contact page lacks %q", want)
		}
	}
	if strings.Contains(body, "jane@example.org") {
		t.Error("private email included although toggled off")
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("owner CSP: %q", csp)
	}
	if rec.Header().Get("X-Robots-Tag") == "" {
		t.Error("owner pages must not be indexed")
	}
	minimal := do(t, h, "GET", "/owner/share/contact", nil, auth).Body.String()
	if strings.Contains(minimal, "41 79 000") || strings.Contains(minimal, "Example Corp") {
		t.Error("minimal card carries contact details")
	}
}

func TestOwnerAppShell(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	m := do(t, h, "GET", "/owner/manifest.webmanifest", nil)
	if !strings.Contains(m.Body.String(), `"scope":"/owner/"`) || !strings.Contains(m.Body.String(), "icon-512.png") {
		t.Errorf("manifest: %s", m.Body)
	}
	if rec := do(t, h, "GET", "/static/icon-192.png", nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("icon: %d", rec.Code)
	}
	sw := do(t, h, "GET", "/owner/sw.js", nil).Body.String()
	for _, want := range []string{"/owner/share/contact?m=1&e=1&w=1", "/owner/share/link", "showNotification"} {
		if !strings.Contains(sw, want) {
			t.Errorf("service worker lacks %q", want)
		}
	}
}

func TestPublicPagesStayScriptFree(t *testing.T) {
	h := newTestServer(t)
	if csp := get(t, h, "/en/").Header().Get("Content-Security-Policy"); strings.Contains(csp, "script-src") {
		t.Errorf("public CSP must not allow scripts: %q", csp)
	}
}

// testUA is what test requests look like unless they say otherwise.
const testUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36"
