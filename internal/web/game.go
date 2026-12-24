package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

// gameState travels in the URL (?s=), so the game needs no cookie and no
// script: found items and endings seen, as bit sets.
type gameState struct {
	Items, Endings uint32
}

func parseState(v string) gameState {
	a, b, _ := strings.Cut(v, ".")
	i, _ := strconv.ParseUint(a, 36, 32)
	e, _ := strconv.ParseUint(b, 36, 32)
	return gameState{Items: uint32(i), Endings: uint32(e)}
}

func (g gameState) String() string {
	return strconv.FormatUint(uint64(g.Items), 36) + "." + strconv.FormatUint(uint64(g.Endings), 36)
}

func (s *Server) gameRoutes(mux *http.ServeMux) {
	if s.profile.Game == nil {
		return
	}
	mux.HandleFunc("GET /game/art/{name}", s.gameArt)
	for _, lang := range s.profile.Languages {
		mux.HandleFunc("GET /"+lang+"/play", s.gameTitle(lang))
		mux.HandleFunc("GET /"+lang+"/play/{scene}", s.gameScene(lang))
		mux.HandleFunc("GET /"+lang+"/achievements", s.gameAchievements(lang))
	}
}

func (s *Server) gameArt(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(r.PathValue("name"), ".svg")
	svg := s.profile.Game.ArtSVG[name]
	if !ok || svg == nil || s.holder(r) == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(svg)
}

type gameLink struct {
	Text, Href string
}

type inventorySlot struct {
	Name, Art string
	Found     bool
}

type gamePage struct {
	Title, Text, Art string
	Choices          []gameLink
	Find             *gameLink
	FoundText        string
	Inventory        []inventorySlot
	ItemsFound       int
	Ending           *content.Ending
	EndingTitle      string
	EndingsSeen      int
	EndingsTotal     int
	EndingKinds      []endingSlot
	Restart          string
	Start            string
	Intro            string
	Unlocked         []badge // achievements unlocked by this very page
	Achievements     string  // link to the achievements page, if any exist
}

type badge struct {
	Title, Text string
	Done        bool
}

// newlyUnlocked returns achievements that hold after but not before.
func (s *Server) newlyUnlocked(lang string, before, after gameState) ([]badge, []string) {
	g := s.profile.Game
	var out []badge
	var ids []string
	for i := range g.Achievements {
		a := &g.Achievements[i]
		if g.Unlocked(a, after.Items, after.Endings) && !g.Unlocked(a, before.Items, before.Endings) {
			out = append(out, badge{Title: a.Title.In(lang), Text: a.Text.In(lang), Done: true})
			ids = append(ids, a.ID)
		}
	}
	return out, ids
}

func (s *Server) achievementsLink(lang string, st gameState) string {
	if len(s.profile.Game.Achievements) == 0 {
		return ""
	}
	return "/" + lang + "/achievements?s=" + url.QueryEscape(st.String())
}

type achievementsPage struct {
	Badges []badge
	Done   int
	Back   string
	Title  string
}

func (s *Server) gameAchievements(lang string) http.HandlerFunc {
	return s.holdersOnly(lang, func(w http.ResponseWriter, r *http.Request, h *store.Holder) {
		g := s.profile.Game
		if len(g.Achievements) == 0 {
			s.notFound(w, r, lang)
			return
		}
		st := parseState(r.URL.Query().Get("s"))
		st.Items &= 1<<len(g.Items) - 1
		st.Endings &= 1<<len(g.Endings) - 1
		page := achievementsPage{Back: "/" + lang + "/play?s=" + url.QueryEscape(st.String()), Title: g.Title.In(lang)}
		for i := range g.Achievements {
			a := &g.Achievements[i]
			b := badge{Title: a.Title.In(lang), Text: a.Text.In(lang), Done: g.Unlocked(a, st.Items, st.Endings)}
			if b.Done {
				page.Done++
			}
			page.Badges = append(page.Badges, b)
		}
		s.renderWith(w, r, http.StatusOK, "achievements", lang, "/achievements?s="+st.String(), page, h.Pass.DisplayLabel())
	})
}

type endingSlot struct {
	Kind, Title string
	Seen        bool
}

func (s *Server) sceneURL(lang, scene string, st gameState) string {
	return "/" + lang + "/play/" + scene + "?s=" + url.QueryEscape(st.String())
}

func (s *Server) gameTitle(lang string) http.HandlerFunc {
	return s.holdersOnly(lang, func(w http.ResponseWriter, r *http.Request, h *store.Holder) {
		g := s.profile.Game
		st := parseState(r.URL.Query().Get("s"))
		s.count(r, "game:title")
		s.renderWith(w, r, http.StatusOK, "game", lang, "/play", gamePage{
			Title: g.Title.In(lang), Intro: g.Intro.In(lang),
			Start:        s.sceneURL(lang, g.Start, gameState{Items: st.Items, Endings: st.Endings}),
			Achievements: s.achievementsLink(lang, st),
		}, h.Pass.DisplayLabel())
	})
}

func (s *Server) gameScene(lang string) http.HandlerFunc {
	return s.holdersOnly(lang, func(w http.ResponseWriter, r *http.Request, holder *store.Holder) {
		g := s.profile.Game
		sc := g.ByID[r.PathValue("scene")]
		if sc == nil {
			s.notFound(w, r, lang)
			return
		}
		st := parseState(r.URL.Query().Get("s"))
		st.Items &= 1<<len(g.Items) - 1
		st.Endings &= 1<<len(g.Endings) - 1
		before := st

		page := gamePage{Title: sc.Title.In(lang), Text: sc.Text.In(lang), Restart: s.sceneURL(lang, g.Start, st)}
		if sc.Art != "" {
			page.Art = "/game/art/" + sc.Art + ".svg"
		}
		if f := sc.Find; f != nil {
			bit := uint32(1) << g.ItemIndex(f.Item)
			if st.Items&bit == 0 {
				next := st
				next.Items |= bit
				page.Find = &gameLink{Text: f.Text.In(lang), Href: s.sceneURL(lang, sc.ID, next) + "&found=" + f.Item}
			} else if r.URL.Query().Get("found") == f.Item {
				before.Items &^= bit // the link that got here found it
				page.FoundText = f.Found.In(lang)
				s.record(r, holder, "game", "item:"+f.Item)
			}
		}
		if e := sc.Ending; e != nil {
			first := st.Endings&(1<<g.EndingIndex(sc.ID)) == 0
			st.Endings |= 1 << g.EndingIndex(sc.ID)
			page.Ending, page.EndingTitle = e, e.Title.In(lang)
			page.Restart = s.sceneURL(lang, g.Start, st)
			if first {
				s.count(r, "game:ending:"+sc.ID)
				s.record(r, holder, "game", "ending:"+sc.ID)
			}
		}
		var ids []string
		page.Unlocked, ids = s.newlyUnlocked(lang, before, st)
		for _, id := range ids {
			s.count(r, "game:achievement:"+id)
			s.record(r, holder, "game", "achievement:"+id)
		}
		page.Achievements = s.achievementsLink(lang, st)
		for _, c := range sc.Choices {
			page.Choices = append(page.Choices, gameLink{Text: c.Text.In(lang), Href: s.sceneURL(lang, c.To, st)})
		}
		for i, it := range g.Items {
			found := st.Items&(1<<i) != 0
			slot := inventorySlot{Found: found}
			if found {
				slot.Name, slot.Art = it.Name.In(lang), "/game/art/"+it.Art+".svg"
				page.ItemsFound++
			}
			page.Inventory = append(page.Inventory, slot)
		}
		page.EndingsTotal = len(g.Endings)
		for i, e := range g.Endings {
			seen := st.Endings&(1<<i) != 0
			if seen {
				page.EndingsSeen++
			}
			slot := endingSlot{Kind: e.Ending.Kind, Seen: seen}
			if seen {
				slot.Title = e.Ending.Title.In(lang)
			}
			page.EndingKinds = append(page.EndingKinds, slot)
		}
		s.renderWith(w, r, http.StatusOK, "game", lang, "/play/"+sc.ID+"?s="+st.String(), page, holder.Pass.DisplayLabel())
	})
}
