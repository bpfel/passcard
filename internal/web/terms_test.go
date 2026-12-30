package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

func testTerms(point string) *content.Terms {
	return &content.Terms{
		Title: content.Text{"en": "Before you come in", "de": "Bevor du eintrittst"}, Intro: content.Text{"en": "Hello", "de": "Hallo"},
		Points: []content.Text{{"en": point, "de": "DE " + point}}, Agree: content.Text{"en": "I agree", "de": "Einverstanden"}, KeepYears: 4,
	}
}

func TestTermsComeFirst(t *testing.T) {
	s := newTestSite(t)
	s.profile.Terms = testTerms("Keep it to yourself.")
	h, ctx := s.Handler(), context.Background()
	now := time.Now()
	s.store.SetClock(func() time.Time { return now })
	p, _ := s.store.NewPass(ctx, "Acme AG", "", store.KindApplication, "", time.Time{})
	link := "/p/" + p.Token
	origin := func(o string) func(*http.Request) { return func(r *http.Request) { r.Header.Set("Origin", o) } }
	browser := func(r *http.Request) { r.Header.Set("User-Agent", testUA) }
	agree := func(version string, opts ...func(*http.Request)) *httptest.ResponseRecorder {
		return do(t, h, "POST", link+"?lang=de", url.Values{"version": {version}}, append(opts, browser)...)
	}

	// Looking opens and stores nothing.
	rec := get(t, h, link+"?lang=de")
	if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, "DE Keep it to yourself.") || !strings.Contains(body, `href="?lang=en"`) || strings.Contains(body, "FULL-ONLY") {
		t.Errorf("terms page: %d %s", rec.Code, body)
	}
	if len(rec.Result().Cookies()) != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "same-origin" {
		t.Errorf("terms page headers: %v", rec.Header())
	}
	// Neither another site nor an outdated page can agree.
	if rec := agree(s.termsVersion(), origin("https://evil.example")); rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin: %d", rec.Code)
	}
	if rec := agree("old", origin(s.cfg.Origin())); rec.Code != 200 || len(rec.Result().Cookies()) != 0 {
		t.Errorf("outdated wording: %d", rec.Code)
	}
	if got, _ := s.store.Pass(ctx, p.ID); got.Devices != 0 || !got.FirstUsedAt.IsZero() {
		t.Error("the Pass counts as used before anyone agreed")
	}

	rec = agree(s.termsVersion(), origin(s.cfg.Origin()))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/de/" || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("agree: %d %v", rec.Code, rec.Header())
	}
	c := rec.Result().Cookies()[0]
	full := func() bool {
		return strings.Contains(do(t, h, "GET", "/en/cv", nil, withCookie(c)).Body.String(), "FULL-ONLY")
	}
	if !full() {
		t.Error("no Full after agreeing")
	}
	list, _ := s.store.PassAgreements(ctx, p.ID)
	if len(list) != 1 || list[0].Lang != "de" || list[0].Label != "Acme AG" || !strings.Contains(list[0].Wording, "1. DE Keep it to yourself.") {
		t.Fatalf("proof: %+v", list)
	}
	if body := do(t, h, "GET", "/owner/passes/"+itoa(p.ID), nil, signedIn(t, s)).Body.String(); !strings.Contains(body, "Agreed to the terms") {
		t.Error("the Owner does not see the agreement")
	}

	// New wording, or a year later: everything in Full waits for a new agreement.
	closed := func(why string) {
		t.Helper()
		for _, path := range []string{"/en/", "/en/cv", "/en/x/hello/"} {
			if rec := do(t, h, "GET", path, nil, withCookie(c)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != link+"?lang=en" {
				t.Errorf("%s: %s: %d %q", why, path, rec.Code, rec.Header().Get("Location"))
			}
		}
		for _, path := range []string{"/en/cv.pdf", "/en/contact.vcf"} {
			if rec := do(t, h, "GET", path, nil, withCookie(c)); rec.Code != http.StatusNotFound {
				t.Errorf("%s: %s: %d", why, path, rec.Code)
			}
		}
		if rec := do(t, h, "GET", "/en/?public", nil, withCookie(c)); rec.Code != 200 || strings.Contains(rec.Body.String(), "contact.vcf") {
			t.Errorf("%s: public card: %d", why, rec.Code)
		}
		if rec := agree(s.termsVersion(), origin(s.cfg.Origin()), withCookie(c)); rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) != 0 || !full() {
			t.Errorf("%s: agreeing again: %d", why, rec.Code)
		}
	}
	s.profile.Terms = testTerms("Keep it secret.")
	closed("new wording")
	now = now.Add(termsRenew + time.Hour)
	closed("a year later")
	if got, _ := s.store.Pass(ctx, p.ID); got.Devices != 1 {
		t.Errorf("agreeing again made %d devices", got.Devices)
	}

	// The proof outlives the log and the device, then goes too.
	if err := s.store.RevokePass(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(1, 0, 0)
	_, _ = s.store.Cleanup(ctx)
	devices, _ := s.store.PassDevices(ctx, p.ID)
	if list, _ := s.store.PassAgreements(ctx, p.ID); len(list) != 3 || len(devices) != 0 {
		t.Errorf("after the log's end: %d agreements, %d devices", len(list), len(devices))
	}
	now = now.AddDate(4, 0, 0)
	_, _ = s.store.Cleanup(ctx)
	if list, _ := s.store.PassAgreements(ctx, p.ID); len(list) != 0 {
		t.Errorf("%d agreements kept too long", len(list))
	}
}

func TestTermsToReadAgain(t *testing.T) {
	s := newTestSite(t)
	if rec := get(t, s.Handler(), "/en/terms"); rec.Code != http.StatusNotFound {
		t.Errorf("terms page without terms: %d", rec.Code)
	}
	if strings.Contains(get(t, s.Handler(), "/en/privacy").Body.String(), "/en/terms") {
		t.Error("privacy notice mentions terms that do not exist")
	}
	s.profile.Terms = testTerms("Keep it to yourself.")
	if body := get(t, s.Handler(), "/en/terms").Body.String(); !strings.Contains(body, "Keep it to yourself.") || strings.Contains(body, "<form") || !strings.Contains(body, `href="/de/terms"`) {
		t.Error("terms cannot be read again")
	}
	if !strings.Contains(get(t, s.Handler(), "/de/privacy").Body.String(), "4 Jahre nach der Zustimmung") {
		t.Error("privacy notice lacks how long the proof is kept")
	}
}
