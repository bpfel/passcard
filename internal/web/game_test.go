package web

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bpfel/passcard/internal/store"
)

var hrefRE = regexp.MustCompile(`href="(/en/play/[^"]+)"`)

func links(body string) []string {
	var out []string
	for _, m := range hrefRE.FindAllStringSubmatch(body, -1) {
		out = append(out, strings.ReplaceAll(m[1], "&amp;", "&"))
	}
	return out
}

func TestGamePlaythrough(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	card := get(t, h, "/en/").Body.String()
	if !strings.Contains(card, `href="/en/play"`) || !strings.Contains(card, "Be Jane for a minute") {
		t.Fatal("card lacks the game link")
	}
	title := get(t, h, "/en/play")
	if title.Code != 200 || len(title.Result().Cookies()) != 0 || strings.Contains(title.Body.String(), "<script") {
		t.Fatalf("title: %d", title.Code)
	}
	desk := get(t, h, links(title.Body.String())[0]).Body.String()
	l := links(desk)
	// find link, choice filter, choice blame
	if len(l) != 3 || !strings.Contains(l[0], "found=mug") {
		t.Fatalf("desk links: %v", l)
	}
	found := get(t, h, l[0]).Body.String()
	if !strings.Contains(found, "A coffee mug. Still warm.") || !strings.Contains(found, `alt="Coffee mug"`) || !strings.Contains(found, "Found 1/1") {
		t.Fatal("item not found")
	}
	if strings.Contains(found, "Something warm") {
		t.Error("find link still shown after finding")
	}
	l = links(found)
	blame := get(t, h, l[1]).Body.String()
	if !strings.Contains(blame, "Parallel universe") || !strings.Contains(blame, "Endings: 1/2") {
		t.Fatal("dystopia ending")
	}
	again := links(blame)[0]
	desk2 := get(t, h, again).Body.String()
	if !strings.Contains(desk2, "Found 1/1") {
		t.Error("items lost on replay")
	}
	end := get(t, h, links(desk2)[0]).Body.String()
	if !strings.Contains(end, "The real story") || !strings.Contains(end, "Endings: 2/2") || !strings.Contains(end, `href="/en/request"`) {
		t.Fatal("true ending")
	}
	// German, art, bad scene, junk state.
	if !strings.Contains(get(t, h, "/de/play/desk?s=0.0").Body.String(), "Der Sensor driftet") {
		t.Error("German scene")
	}
	if rec := get(t, h, "/game/art/desk.svg"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("art: %d", rec.Code)
	}
	if rec := get(t, h, "/game/art/nope.svg"); rec.Code != 404 {
		t.Errorf("missing art: %d", rec.Code)
	}
	if rec := get(t, h, "/en/play/nope"); rec.Code != 404 {
		t.Errorf("missing scene: %d", rec.Code)
	}
	if rec := get(t, h, "/en/play/desk?s=zzzzzzzzzzzz.%3Cscript%3E"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Found 1/1") {
		t.Errorf("junk state: %d", rec.Code)
	}
}

func TestGameLoggedForHolders(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	p, _ := s.store.NewPass(ctx, "Player", store.KindManual, "", time.Time{})
	c := openPassLink(t, h, p, testUA)
	do(t, h, "GET", "/en/play/desk?s=0.0&found=mug", nil, withCookie(c)) // not found yet: nothing logged
	do(t, h, "GET", "/en/play/desk?s=1.0&found=mug", nil, withCookie(c))
	do(t, h, "GET", "/en/play/blame?s=1.0", nil, withCookie(c))
	do(t, h, "GET", "/en/play/blame?s=1.2", nil, withCookie(c)) // seen before: not again
	ev, _ := s.store.PassEvents(ctx, p.ID, 20)
	var got []string
	for _, e := range ev {
		if e.Kind == "game" {
			got = append(got, e.Detail)
		}
	}
	if strings.Join(got, ",") != "ending:blame,achievement:caffeinated,item:mug" {
		t.Errorf("game events: %v", got)
	}
	page := do(t, h, "GET", "/owner/passes/1", nil, signedIn(t, s)).Body.String()
	if !strings.Contains(page, "Game: found the mug") {
		t.Error("pass page lacks the game log")
	}
}

func TestAchievements(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	// Finding the mug unlocks "Caffeinated" on exactly that page.
	found := get(t, h, "/en/play/desk?s=1.0&found=mug").Body.String()
	if !strings.Contains(found, "Achievement unlocked") || !strings.Contains(found, "Caffeinated") {
		t.Fatal("no unlock on finding")
	}
	if again := get(t, h, "/en/play/desk?s=1.0").Body.String(); strings.Contains(again, "Achievement unlocked") {
		t.Error("unlock shown again")
	}
	// Faking found= without the bit set does nothing.
	if fake := get(t, h, "/en/play/desk?s=0.0&found=mug").Body.String(); strings.Contains(fake, "Achievement unlocked") {
		t.Error("unlock without the item")
	}
	// Seeing the second ending unlocks "Both worlds".
	if end := get(t, h, "/en/play/filter?s=1.2").Body.String(); !strings.Contains(end, "Both worlds") {
		t.Error("no unlock for all endings")
	}
	if end := get(t, h, "/en/play/filter?s=1.3").Body.String(); strings.Contains(end, "Achievement unlocked") {
		t.Error("revisiting an ending unlocks again")
	}
	page := get(t, h, "/en/achievements?s=1.0")
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, "1/2") || !strings.Contains(body, "🔒 ???") || strings.Contains(body, "Both worlds") {
		t.Errorf("achievements page: %d", page.Code)
	}
	if !strings.Contains(get(t, h, "/de/achievements?s=1.3").Body.String(), "2/2") {
		t.Error("German page, all done")
	}
	if c := get(t, h, "/en/achievements").Result().Cookies(); len(c) != 0 {
		t.Error("achievements set a cookie")
	}
}
