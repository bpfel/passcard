package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bpfel/passcard/internal/store"
)

func TestCountsAreCookielessAggregates(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	get(t, h, "/en/", "Referer", "https://www.linkedin.com/feed/")
	get(t, h, "/en/")
	get(t, h, "/de/request", "Referer", "https://card.example.org/de/")
	get(t, h, "/en/", "User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1)")
	rec := get(t, h, "/en/")
	for _, c := range rec.Result().Cookies() {
		t.Errorf("public page set cookie %s", c.Name)
	}
	counts, _ := s.store.Counts(ctx, 1)
	got := map[string]int{}
	for _, c := range counts {
		got[c.Key] = c.N
	}
	want := map[string]int{"view:public:card:en": 3, "view:public:request:de": 1, "ref:linkedin.com": 1, "bot:view:public:card:en": 1}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s = %d, want %d (all: %v)", k, got[k], n, got)
		}
	}
	page := do(t, h, "GET", "/owner/stats", nil, signedIn(t, s)).Body.String()
	for _, w := range []string{"<strong>4</strong> page views", "linkedin.com", "1 bot requests", `<svg class="chart"`} {
		if !strings.Contains(page, w) {
			t.Errorf("stats page lacks %q", w)
		}
	}
	if strings.Contains(page, "style=") {
		t.Error("stats page uses inline styles, which the Owner CSP blocks")
	}
}

func TestLinkPreviewDoesNotUseUpPass(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	pool, _ := s.store.FillPool(ctx)
	p := pool[0]
	for _, ua := range []string{"Slackbot-LinkExpanding 1.0", "WhatsApp/2.23", "TelegramBot (like TwitterBot)", ""} {
		rec := do(t, h, "GET", "/p/"+p.Token, nil, func(r *http.Request) { r.Header.Set("User-Agent", ua) })
		if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%q: %d, cookies %v", ua, rec.Code, rec.Result().Cookies())
		}
	}
	got, _ := s.store.Pass(ctx, p.ID)
	if got.Kind != store.KindPool || !got.FirstUsedAt.IsZero() {
		t.Errorf("preview used up the Pass: %+v", got)
	}
}

func TestApplicationReturnAlert(t *testing.T) {
	s := newTestSite(t)
	s.push.Test = true
	h := s.Handler()
	ctx := context.Background()
	now := time.Now()
	s.store.SetClock(func() time.Time { return now })
	p, _ := s.store.NewPass(ctx, "Acme AG", "", store.KindApplication, "", time.Time{})
	c := openPassLink(t, h, p, testUA)
	do(t, h, "GET", "/en/cv", nil, withCookie(c))
	now = now.Add(2 * time.Hour)
	do(t, h, "GET", "/en/", nil, withCookie(c))
	if len(s.push.Sent) != 1 || s.push.Sent[0].Title != "Pass opened" {
		t.Fatalf("pushes after first day: %+v", s.push.Sent)
	}
	now = now.Add(3 * 24 * time.Hour)
	do(t, h, "GET", "/en/", nil, withCookie(c))
	do(t, h, "GET", "/en/cv", nil, withCookie(c))
	if len(s.push.Sent) != 2 || s.push.Sent[1].Title != "Application reopened" {
		t.Fatalf("pushes after return: %+v", s.push.Sent)
	}
	// A colleague opening it days later on a new device also counts.
	now = now.Add(2 * 24 * time.Hour)
	openPassLink(t, h, p, "Mozilla/5.0 (iPhone) Safari/605.1")
	if len(s.push.Sent) != 3 || s.push.Sent[2].Title != "Application reopened" {
		t.Fatalf("pushes after new device: %+v", s.push.Sent)
	}
}

func TestForwardedPassAlert(t *testing.T) {
	s := newTestSite(t)
	s.push.Test = true
	h := s.Handler()
	p, _ := s.store.NewPass(context.Background(), "Bob", "", store.KindManual, "", time.Time{})
	for i := 0; i < 5; i++ {
		openPassLink(t, h, p, testUA)
	}
	var titles []string
	for _, m := range s.push.Sent {
		titles = append(titles, m.Title)
	}
	if strings.Join(titles, "|") != "Pass opened|Pass on a new device|Pass on a new device|Pass on a 4th device|Pass on a new device" {
		t.Errorf("pushes: %v", titles)
	}
}

func TestPassLogRetention(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	now := time.Now()
	s.store.SetClock(func() time.Time { return now })
	gone, _ := s.store.NewPass(ctx, "old", "Acme", store.KindManual, "met at a fair", time.Time{})
	kept, _ := s.store.NewPass(ctx, "live", "", store.KindManual, "", time.Time{})
	openPassLink(t, h, gone, testUA)
	openPassLink(t, h, kept, testUA)
	_ = s.store.RevokePass(ctx, gone.ID)
	now = now.Add(89 * 24 * time.Hour)
	_, _ = s.store.Cleanup(ctx)
	if ev, _ := s.store.PassEvents(ctx, gone.ID, 10); len(ev) == 0 {
		t.Fatal("log deleted before 90 days")
	}
	if p, _ := s.store.Pass(ctx, gone.ID); p.Label != "old" || p.Company != "Acme" || p.Note == "" {
		t.Error("name cleared before 90 days")
	}
	now = now.Add(2 * 24 * time.Hour)
	_, _ = s.store.Cleanup(ctx)
	if ev, _ := s.store.PassEvents(ctx, gone.ID, 10); len(ev) != 0 {
		t.Error("revoked Pass log kept after 90 days")
	}
	if d, _ := s.store.PassDevices(ctx, gone.ID); len(d) != 0 {
		t.Error("revoked Pass devices kept")
	}
	if ev, _ := s.store.PassEvents(ctx, kept.ID, 10); len(ev) == 0 {
		t.Error("live Pass log deleted")
	}
	if p, err := s.store.Pass(ctx, gone.ID); err != nil {
		t.Error("the Pass record itself should stay")
	} else if p.Label+p.Company+p.Note != "" {
		t.Errorf("still says whom it was for: %q %q %q", p.Label, p.Company, p.Note)
	}
	if p, _ := s.store.Pass(ctx, kept.ID); p.Label != "live" {
		t.Error("live Pass lost its label")
	}
}

// Every way into the Owner app is announced to the devices that have
// notifications on, recovery before it signs them out.
func TestOwnerAlerts(t *testing.T) {
	s := newTestSite(t)
	s.push.Test = true
	h := s.Handler()
	codes, err := s.store.NewRecoveryCodes(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if do(t, h, "POST", "/owner/recover", url.Values{"code": {"wrong"}}); len(s.push.Sent) != 0 {
		t.Fatalf("a wrong code was announced: %+v", s.push.Sent)
	}
	do(t, h, "POST", "/owner/recover", url.Values{"code": {codes[0]}})
	if len(s.push.Sent) != 1 || s.push.Sent[0].Title != "Recovery code used" {
		t.Fatalf("pushes: %+v", s.push.Sent)
	}
}
