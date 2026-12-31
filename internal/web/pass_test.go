package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

// openPassLink follows a Pass link and returns the device cookie it sets.
func openPassLink(t *testing.T, h http.Handler, p *store.Pass, ua string) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest("GET", "/p/"+p.Token, nil)
	req.Header.Set("User-Agent", ua)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("open pass: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Error("pass link page must not send a referrer")
	}
	for _, c := range rec.Result().Cookies() {
		if strings.HasSuffix(c.Name, passCookie) {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("weak pass cookie: %+v", c)
			}
			return c
		}
	}
	t.Fatal("no pass cookie")
	return nil
}

// asHolder serves the site as seen from a device that holds a Pass.
func asHolder(t *testing.T, s *Server) http.Handler {
	t.Helper()
	p, err := s.store.NewPass(context.Background(), "Test holder", "Test AG", store.KindManual, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	c := openPassLink(t, h, p, testUA)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(c)
		h.ServeHTTP(w, r)
	})
}

func withCookie(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }

func TestPassGrantsFull(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	p, err := s.store.NewPass(ctx, "Acme AG – Head of X", "", store.KindApplication, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	c := openPassLink(t, h, p, "Mozilla/5.0 (Linux; Android 15) Chrome/140")
	for path, want := range map[string][]string{
		"/en/":   {"Full view for", "Acme AG – Head of X", `href="/en/contact.vcf"`, `href="/en/cv.pdf" download>Classic CV<svg class="get"`},
		"/de/cv": {"FULL-ONLY-DETAIL: modellbasierte"},
	} {
		if path == "/de/cv" { // without a PDF, the CV is a page
			delete(s.profile.CVPDFBytes, "de")
		}
		rec := do(t, h, "GET", path, nil, withCookie(c))
		body := rec.Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s with Pass lacks %q", path, w)
			}
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("%s: Full must not be cached, got %q", path, cc)
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Cookie") {
			t.Errorf("%s: missing Vary: Cookie", path)
		}
	}
	pdf := do(t, h, "GET", "/en/cv.pdf", nil, withCookie(c))
	if pdf.Code != http.StatusOK || !strings.HasPrefix(pdf.Body.String(), "%PDF-") {
		t.Errorf("cv.pdf with Pass: %d", pdf.Code)
	}
	events, _ := s.store.PassEvents(ctx, p.ID, 50)
	kinds := map[string]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	if kinds["open"] != 1 || kinds["view"] != 2 || kinds["download"] != 1 {
		t.Errorf("logged events: %v", kinds)
	}
}

// The contact details are for Pass holders: beside the form and as a card.
func TestContactDetails(t *testing.T) {
	s := newTestSite(t)
	h, holder := s.Handler(), asHolder(t, s)
	const email = "jane@example.org"
	page := get(t, holder, "/de/contact")
	if body := page.Body.String(); !strings.Contains(body, email) || !strings.Contains(body, "000 00 00") || !strings.Contains(body, "Melde dich") {
		t.Error("holder's contact page lacks the details")
	}
	if cc := page.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("contact page may be cached: %q", cc)
	}
	vcf := get(t, holder, "/en/contact.vcf")
	if vcf.Code != 200 || !strings.HasPrefix(vcf.Header().Get("Content-Type"), "text/vcard") || !strings.Contains(vcf.Body.String(), email) {
		t.Errorf("contact card: %d %v", vcf.Code, vcf.Header())
	}
	if rec := get(t, h, "/en/contact.vcf"); rec.Code != http.StatusNotFound {
		t.Errorf("contact card without a Pass: %d", rec.Code)
	}
	for _, p := range []string{"/en/", "/en/contact", "/en/contact.vcf"} {
		if body := get(t, h, p).Body.String(); strings.Contains(body, email) || strings.Contains(body, "000 00 00") || strings.Contains(body, `id="reach"`) {
			t.Errorf("%s shows contact details without a Pass", p)
		}
	}
	if card := get(t, holder, "/en/?public").Body.String(); strings.Contains(card, "contact.vcf") || !strings.Contains(card, "Request further access") {
		t.Error("?public should show the Public card")
	}
}

func TestNoPassNoFull(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	if rec := do(t, h, "GET", "/en/cv.pdf", nil); rec.Code != http.StatusNotFound {
		t.Errorf("cv.pdf without Pass: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/p/not-a-real-token", nil); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "FULL-ONLY") {
		t.Errorf("bogus pass: %d", rec.Code)
	}
	bogus := &http.Cookie{Name: s.cookieName(passCookie), Value: "forged"}
	if body := do(t, h, "GET", "/en/", nil, withCookie(bogus)).Body.String(); strings.Contains(body, "FULL-ONLY") || strings.Contains(body, "jane@example.org") {
		t.Error("forged cookie got Full")
	}
}

func TestRevokeAndExpiryEndFull(t *testing.T) {
	s := newTestSite(t)
	s.profile.CVPDFBytes = nil // the CV as a page
	h := s.Handler()
	ctx := context.Background()
	now := time.Now()
	s.store.SetClock(func() time.Time { return now })
	p, _ := s.store.NewPass(ctx, "Revoke me", "", store.KindManual, "", now.Add(48*time.Hour))
	c := openPassLink(t, h, p, "ua")
	if !strings.Contains(do(t, h, "GET", "/en/cv", nil, withCookie(c)).Body.String(), "FULL-ONLY") {
		t.Fatal("valid pass should show Full")
	}
	now = now.Add(49 * time.Hour)
	if strings.Contains(do(t, h, "GET", "/en/cv", nil, withCookie(c)).Body.String(), "FULL-ONLY") {
		t.Error("expired pass still shows Full")
	}
	if rec := do(t, h, "GET", "/p/"+p.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("expired pass link: %d", rec.Code)
	}
	now = now.Add(-49 * time.Hour)
	auth := signedIn(t, s)
	if rec := do(t, h, "POST", "/owner/passes/"+itoa(p.ID)+"/revoke", url.Values{}, auth); rec.Code != http.StatusSeeOther {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if strings.Contains(do(t, h, "GET", "/en/cv", nil, withCookie(c)).Body.String(), "FULL-ONLY") {
		t.Error("revoked pass still shows Full")
	}
}

func TestPoolPassLifecycle(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	auth := signedIn(t, s)
	body := do(t, h, "GET", "/owner/share/pool", nil, auth).Body.String()
	if strings.Count(body, "Offline Pass #") != store.PoolSize {
		t.Fatalf("pool page should show %d Passes", store.PoolSize)
	}
	pool, _ := s.store.Pool(ctx)
	first := pool[0]
	// Contact Card with "include Pass" carries the first pooled Pass.
	if cb := do(t, h, "GET", "/owner/share/contact?m=1&e=0&w=0&p=1", nil, auth).Body.String(); !strings.Contains(cb, "Includes Offline Pass #"+itoa(first.ID)) {
		t.Error("contact card does not include the pooled Pass")
	}
	openPassLink(t, h, first, "ua")
	got, _ := s.store.Pass(ctx, first.ID)
	if got.Kind != store.KindInPerson || got.ExpiresAt.IsZero() {
		t.Errorf("pooled pass after use: kind %s, expires %v", got.Kind, got.ExpiresAt)
	}
	if pool, _ := s.store.FillPool(ctx); len(pool) != store.PoolSize || pool[0].ID == first.ID {
		t.Error("pool was not refilled after a Pass left it")
	}
	// Labelling works from the pool page form.
	if rec := do(t, h, "POST", "/owner/passes/"+itoa(first.ID), url.Values{"label": {"Met at Swissmem"}, "expires": {"keep"}, "next": {"/owner/share/pool"}}, auth); rec.Header().Get("Location") != "/owner/share/pool" {
		t.Errorf("label: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	got, _ = s.store.Pass(ctx, first.ID)
	if got.Label != "Met at Swissmem" || got.ExpiresAt.IsZero() {
		t.Errorf("after label: %+v", got)
	}
}

func TestOwnerPassPages(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	auth := signedIn(t, s)
	rec := do(t, h, "POST", "/owner/passes", url.Values{"label": {"Jane Recruiter"}, "company": {"Hire & Co"}, "kind": {"application"}, "expires": {"never"}}, auth)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(rec.Header().Get("Location"), "/owner/passes/"), 10, 64)
	detail := do(t, h, "GET", rec.Header().Get("Location"), nil, auth).Body.String()
	for _, want := range []string{"Jane Recruiter", `value="Hire &amp; Co"`, "https://card.example.org/p/", "<svg", "Revoke this Pass"} {
		if !strings.Contains(detail, want) {
			t.Errorf("pass page lacks %q", want)
		}
	}
	if rec := do(t, h, "POST", "/owner/passes", url.Values{"label": {""}}, auth); rec.Code != http.StatusBadRequest {
		t.Errorf("empty label: %d", rec.Code)
	}
	if !strings.Contains(do(t, h, "GET", "/owner/passes", nil, auth).Body.String(), "Jane Recruiter") {
		t.Error("list lacks the pass")
	}
	if rec := do(t, h, "POST", "/owner/passes/1", url.Values{"label": {"Jane Recruiter"}, "expires": {"keep"}, "next": {"https://evil.example"}}, auth); rec.Header().Get("Location") == "https://evil.example" {
		t.Error("open redirect via next")
	}
	// The company has its own field; a form without it leaves it and the note alone.
	for _, c := range []struct {
		form          url.Values
		company, note string
	}{
		{url.Values{"company": {" Acme AG "}, "note": {"met in Bern"}}, "Acme AG", "met in Bern"},
		{url.Values{}, "Acme AG", "met in Bern"},
		{url.Values{"company": {""}, "note": {""}}, "", ""},
	} {
		c.form.Set("label", "Jane")
		c.form.Set("expires", "keep")
		do(t, h, "POST", rec.Header().Get("Location"), c.form, auth)
		if p, _ := s.store.Pass(context.Background(), id); p.Company != c.company || p.Note != c.note {
			t.Errorf("after %v: company %q, note %q", c.form, p.Company, p.Note)
		}
	}
	// Owner pages about Passes need the Owner.
	if rec := do(t, h, "GET", "/owner/passes", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("passes without session: %d", rec.Code)
	}
}

func itoa(n int64) string { return strconvFormat(n) }

func strconvFormat(n int64) string { return fmt.Sprint(n) }

func TestCVPDFPerLanguage(t *testing.T) {
	s := newTestSite(t)
	s.profile.CVPDFBytes = map[string][]byte{"en": []byte("%PDF- english"), "de": []byte("%PDF- deutsch")}
	s.profile.CVPDFName = content.Text{"en": "CV.pdf", "de": "Lebenslauf.pdf"}
	h := asHolder(t, s)
	for lang, want := range map[string][2]string{"en": {"english", "CV.pdf"}, "de": {"deutsch", "Lebenslauf.pdf"}} {
		rec := get(t, h, "/"+lang+"/cv.pdf")
		if !strings.Contains(rec.Body.String(), want[0]) || !strings.Contains(rec.Header().Get("Content-Disposition"), `"`+want[1]+`"`) {
			t.Errorf("%s: %q %v", lang, rec.Body, rec.Header())
		}
	}
	// With a PDF there is no page: old links to it lead to the download.
	if rec := get(t, h, "/de/cv"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/de/cv.pdf" {
		t.Errorf("page beside the PDF: %d %v", rec.Code, rec.Header())
	}
	s.profile.CVPDFBytes = nil
	if body := get(t, h, "/en/").Body.String(); !strings.Contains(body, `href="/en/cv">`) || get(t, h, "/en/cv").Code != http.StatusOK {
		t.Error("without a PDF, the CV should be a page")
	}
	if strings.Contains(get(t, h, "/en/").Body.String(), "cv.pdf") || get(t, h, "/en/cv.pdf").Code != http.StatusNotFound {
		t.Error("offers a PDF that is not there")
	}
}

// The photo is Full only: neither its address nor a hint of it is Public.
func TestPhoto(t *testing.T) {
	s := newTestSite(t)
	s.profile.Owner.Photo, s.profile.PhotoBytes = "me.jpg", []byte("\xff\xd8\xff-photo")
	h, holder := s.Handler(), asHolder(t, s)
	if rec := get(t, h, "/photo"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "-photo") {
		t.Errorf("photo without a Pass: %d", rec.Code)
	}
	if card := get(t, h, "/en/").Body.String(); strings.Contains(card, "/photo") || strings.Contains(card, "<img") {
		t.Error("public card shows or mentions a picture")
	}
	rec := get(t, holder, "/photo")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(rec.Header().Get("Cache-Control"), "private") {
		t.Errorf("photo with a Pass: %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(get(t, holder, "/en/").Body.String(), `src="/photo"`) {
		t.Error("holder's card lacks the photo")
	}
	if get(t, holder, "/photo/phone").Code != http.StatusNotFound || strings.Contains(get(t, holder, "/en/").Body.String(), "/photo/phone") {
		t.Error("offers a phone photo that is not there")
	}
	s.profile.PhotoPhoneBytes = []byte("\xff\xd8\xff-phone")
	if rec := get(t, h, "/photo/phone"); rec.Code != http.StatusNotFound || strings.HasPrefix(rec.Body.String(), "\xff") {
		t.Errorf("phone photo without a Pass: %d", rec.Code)
	}
	if get(t, holder, "/photo/phone").Body.String() != "\xff\xd8\xff-phone" || !strings.Contains(get(t, holder, "/en/").Body.String(), `srcset="/photo/phone"`) {
		t.Error("holder's card lacks the phone photo")
	}
	s.profile.PhotoPhoneBytes = nil
	s.profile.PhotoBytes = nil
	if get(t, holder, "/photo").Code != http.StatusNotFound || strings.Contains(get(t, holder, "/en/").Body.String(), "/photo") {
		t.Error("offers a photo that is not there")
	}
}

// A holder reading the privacy page still looks signed in; nobody else's copy
// of the page may carry their name.
func TestHolderKeepsBannerOnPublicPages(t *testing.T) {
	s := newTestSite(t)
	h := asHolder(t, s)
	for path, code := range map[string]int{"/en/privacy": 200, "/en/nothing-here": 404} {
		w := get(t, h, path)
		if w.Code != code || !strings.Contains(w.Body.String(), "full-banner") || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s as holder: %d %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
		if w := get(t, s.Handler(), path); strings.Contains(w.Body.String(), "full-banner") {
			t.Errorf("%s shows a holder to the public", path)
		}
	}
}

func TestInvalidPassKeepsLanguage(t *testing.T) {
	w := get(t, newTestServer(t), "/p/nope?lang=de", "Accept-Language", "en")
	if w.Code != http.StatusNotFound || w.Header().Get("Content-Language") != "de" || !strings.Contains(w.Body.String(), `href="?lang=en"`) {
		t.Errorf("%d %q", w.Code, w.Header().Get("Content-Language"))
	}
}

func TestNewPassKeepsInputOnError(t *testing.T) {
	s := newTestSite(t)
	w := do(t, s.Handler(), "POST", "/owner/passes", url.Values{"label": {" "}, "company": {"Acme"}, "note": {"met at a fair"}, "kind": {"application"}, "expires": {"90d"}}, signedIn(t, s))
	b := w.Body.String()
	for _, want := range []string{`value="Acme"`, "met at a fair", `value="90d" selected`, `value="application" selected`} {
		if !strings.Contains(b, want) {
			t.Errorf("missing %s (%d)", want, w.Code)
		}
	}
}

// An offline Pass opened before the Owner labels it shows no internal name.
func TestUnlabeledPassBanner(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	pool, err := s.store.FillPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := openPassLink(t, h, pool[0], testUA)
	for path, want := range map[string]string{"/en/": ">Full view</p>", "/de/": ">Vollansicht</p>"} {
		body := do(t, h, "GET", path, nil, withCookie(c)).Body.String()
		if !strings.Contains(body, want) || strings.Contains(body, "Pass #") {
			t.Errorf("%s: banner should read %q without an internal name", path, want)
		}
	}
}
