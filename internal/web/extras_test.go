package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bpfel/passcard/internal/store"
)

func postEvent(h http.Handler, body, origin string) int {
	req := httptest.NewRequest("POST", "/en/x/hello/event", strings.NewReader(body))
	req.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestExtraNeedsPass(t *testing.T) {
	s := newTestSite(t)
	h, holder := s.Handler(), asHolder(t, s)
	if strings.Contains(get(t, h, "/en/").Body.String(), "/x/hello/") {
		t.Error("public card links to a Pass-only extra")
	}
	if !strings.Contains(get(t, holder, "/de/").Body.String(), `href="/de/x/hello/">Sag hallo</a>`) {
		t.Error("holder's card lacks the extra")
	}
	for _, f := range []string{"", "hello.js", "nope"} {
		rec := get(t, h, "/en/x/hello/"+f)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/en/request" {
			t.Errorf("%q without a Pass: %d", f, rec.Code)
		}
	}
	rec := get(t, holder, "/en/x/hello/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Hello!") {
		t.Fatalf("extra: %d", rec.Code)
	}
	if rec := get(t, holder, "/en/x/hello/hello.js"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Errorf("script: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, f := range []string{"nope", ".git/config", "../../profile.yaml", "%2e%2e/%2e%2e/profile.yaml", "."} {
		if rec := get(t, holder, "/en/x/hello/"+f); strings.Contains(rec.Body.String(), "Jane Doe\n") || rec.Code == 200 {
			t.Errorf("%q: %d", f, rec.Code)
		}
	}
}

// An extra may greet the visitor by the label and the company of the Pass.
func TestExtraVisitor(t *testing.T) {
	s := newTestSite(t)
	if rec := get(t, s.Handler(), "/en/x/hello/visitor"); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"label":"","company":""}` {
		t.Errorf("without a Pass: %d %s", rec.Code, rec.Body.String())
	}
	rec := get(t, asHolder(t, s), "/en/x/hello/visitor")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"label":"Test holder","company":"Test AG"}` {
		t.Errorf("with a Pass: %s", got)
	}
	if c := rec.Header().Get("Cache-Control"); c != "private, no-store" {
		t.Errorf("Cache-Control %q", c)
	}
}

// An unknown extra gets the site's own "not found" page, in its language.
func TestExtraUnknown(t *testing.T) {
	h := newTestSite(t).Handler()
	for _, lang := range []string{"en", "de"} {
		for _, p := range []string{"", "nope", "nope/", "nope/file.js"} {
			rec := get(t, h, "/"+lang+"/x/"+p)
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `<html lang="`+lang+`"`) || !strings.Contains(rec.Body.String(), "latte") {
				t.Errorf("/%s/x/%s: %d %.80q", lang, p, rec.Code, rec.Body.String())
			}
		}
	}
}

// An extra's script must not reach the rest of the site.
func TestExtraCSP(t *testing.T) {
	csp := get(t, asHolder(t, newTestSite(t)), "/en/x/hello/").Header().Get("Content-Security-Policy")
	own := "https://card.example.org/en/x/hello/"
	for _, want := range []string{"default-src 'none'", "script-src " + own + ";", "connect-src " + own + ";", "form-action 'none'", "frame-ancestors 'none'", "sandbox allow-scripts allow-same-origin"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP lacks %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"'self'", "unsafe", "allow-popups", "allow-forms", "allow-downloads"} {
		if strings.Contains(csp, bad) {
			t.Errorf("CSP has %q: %s", bad, csp)
		}
	}
}

func TestExtraPublic(t *testing.T) {
	s := newTestSite(t)
	s.profile.Extras[0].Public = true
	s.extraMux = http.NewServeMux()
	if err := s.extraRoutes(s.extraMux); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	if !strings.Contains(get(t, h, "/en/").Body.String(), "/en/x/hello/") || get(t, h, "/en/x/hello/").Code != 200 {
		t.Error("public extra is not open")
	}
}

func TestExtraEvents(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	p, _ := s.store.NewPass(ctx, "Player", "", store.KindManual, "", time.Time{})
	c := openPassLink(t, h, p, testUA)
	holder := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.AddCookie(c); h.ServeHTTP(w, r) })
	const own = "https://card.example.org"
	get(t, holder, "/en/x/hello/")
	for _, e := range []struct {
		body, origin string
		want         int
	}{
		{"waved", own, 204}, {"end:true", own, 204}, {"<b>x</b>", own, 400}, {"", own, 400},
		{strings.Repeat("a", 200), own, 400}, {"waved", "https://evil.example", 403}, {"waved", "null", 403},
	} {
		if got := postEvent(holder, e.body, e.origin); got != e.want {
			t.Errorf("event %.20q from %s: %d, want %d", e.body, e.origin, got, e.want)
		}
	}
	if got := postEvent(h, "waved", own); got != 204 {
		t.Errorf("event without a Pass: %d", got)
	}
	ev, _ := s.store.PassEvents(ctx, p.ID, 20)
	var got []string
	for _, e := range ev {
		if e.Kind == "extra" {
			got = append(got, describeEvent(e))
		}
	}
	if strings.Join(got, "|") != "hello: end:true|hello: waved|hello: opened" {
		t.Errorf("log: %v", got)
	}
}

// An extra marked as the CV leads the Card; the built-in page stays beside it.
func TestExtraAsCV(t *testing.T) {
	s := newTestSite(t)
	h, holder := s.Handler(), asHolder(t, s)
	const own, builtin = `href="/en/x/hello/"`, `href="/en/cv.pdf" download`
	card := get(t, holder, "/en/").Body.String()
	_, tiles, _ := strings.Cut(card, `class="doors"`)
	tiles, last, _ := strings.Cut(tiles, "</ul>")
	if !strings.Contains(last, own) || !strings.Contains(last, `popovertarget="reach"`) || strings.Contains(card, `href="/en/request"`) {
		t.Error("the buttons should follow the tiles, without the public one")
	}
	if strings.Count(card, own) != 1 || strings.Contains(tiles, own) || !strings.Contains(tiles, builtin) {
		t.Error("an ordinary extra should be a button, and only the CV a tile")
	}
	s.profile.Extras[0].CV = true
	card = get(t, holder, "/en/").Body.String()
	if strings.Count(card, own) != 1 || strings.Count(card, builtin) != 1 || strings.Index(card, own) > strings.Index(card, builtin) {
		t.Error("the CV extra should come first, then the built-in CV")
	}
	if strings.Contains(get(t, h, "/en/").Body.String(), own) {
		t.Error("public card links to the CV extra")
	}
	if csp := s.extraCSP("en", s.profile.Extras[0]); !strings.HasSuffix(csp, " allow-downloads") {
		t.Errorf("the CV extra cannot offer the PDF: %s", csp)
	}
}

// An open extra can tell that a deploy changed it.
func TestExtraVersion(t *testing.T) {
	s := newTestSite(t)
	rec := get(t, s.Handler(), "/en/x/hello/version")
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), `{"version":"`) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("version: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	v := func(files fstest.MapFS) string {
		got, err := extraVersion(files)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	a := fstest.MapFS{"index.html": {Data: []byte("<p>one")}, "img/a.jpg": {Data: []byte("x")}}
	b := fstest.MapFS{"index.html": {Data: []byte("<p>two")}, "img/a.jpg": {Data: []byte("x")}}
	c := fstest.MapFS{"index.html": {Data: []byte("<p>one")}, "img/b.jpg": {Data: []byte("x")}}
	first, again := v(a), v(a)
	if first != again || first == v(b) || first == v(c) {
		t.Error("the version must follow the files' names and contents, and only them")
	}
}
