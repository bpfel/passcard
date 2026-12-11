package content

import (
	"bytes"
	"fmt"
	"regexp"

	"gopkg.in/yaml.v3"

	"github.com/bpfel/passcard/internal/pixel"
)

// Game is a short branching story told in pixel-art scenes. It is loaded
// from the file named by the profile's `game` field.
type Game struct {
	Title  Text    `yaml:"title"`
	Intro  Text    `yaml:"intro"`
	Start  string  `yaml:"start"`
	Items  []Item  `yaml:"items"`
	Scenes []Scene `yaml:"scenes"`
	// Achievements are cosmetic badges for what a player has done.
	Achievements []Achievement `yaml:"achievements"`
	// Art maps a name to a pixel grid (the avatar format), inline.
	Art map[string]string `yaml:"art"`

	// Derived at load time.
	ArtSVG  map[string][]byte `yaml:"-"`
	ByID    map[string]*Scene `yaml:"-"`
	Endings []*Scene          `yaml:"-"` // in file order; their index is their bit in the state
}

// Item is a hidden object the player can find.
type Item struct {
	ID   string `yaml:"id"`
	Name Text   `yaml:"name"`
	Art  string `yaml:"art"`
}

// Scene is one page of the story.
type Scene struct {
	ID      string   `yaml:"id"`
	Art     string   `yaml:"art"`
	Title   Text     `yaml:"title"`
	Text    Text     `yaml:"text"`
	Find    *Find    `yaml:"find"`
	Choices []Choice `yaml:"choices"`
	Ending  *Ending  `yaml:"ending"`
}

// Find hides an item in a scene behind an easy-to-miss line.
type Find struct {
	Item  string `yaml:"item"`
	Text  Text   `yaml:"text"`  // the inconspicuous link
	Found Text   `yaml:"found"` // shown once found
}

// Choice leads to another scene.
type Choice struct {
	Text Text   `yaml:"text"`
	To   string `yaml:"to"`
}

// Achievement is unlocked when its condition holds. Exactly one of the
// condition fields is set.
type Achievement struct {
	ID    string `yaml:"id"`
	Title Text   `yaml:"title"`
	Text  Text   `yaml:"text"`
	// Item: this item was found. Items: "all".
	Item  string `yaml:"item"`
	Items string `yaml:"items"`
	// Ending: this ending was reached. Endings: "all", or an ending kind
	// ("dystopia") meaning every ending of that kind.
	Ending  string `yaml:"ending"`
	Endings string `yaml:"endings"`
}

// Unlocked reports whether a holds for the found items and seen endings.
func (g *Game) Unlocked(a *Achievement, items, endings uint32) bool {
	switch {
	case a.Item != "":
		return items&(1<<g.ItemIndex(a.Item)) != 0
	case a.Items == "all":
		return len(g.Items) > 0 && items == 1<<len(g.Items)-1
	case a.Ending != "":
		return endings&(1<<g.EndingIndex(a.Ending)) != 0
	case a.Endings != "":
		for i, e := range g.Endings {
			if (a.Endings == "all" || a.Endings == e.Ending.Kind) && endings&(1<<i) == 0 {
				return false
			}
		}
		return true
	}
	return false
}

// Ending marks a final scene. Kind is "true" (the real story), "fine" (a
// happy alternative) or "dystopia" (a parallel universe).
type Ending struct {
	Kind  string `yaml:"kind"`
	Title Text   `yaml:"title"`
}

var gameID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,30}$`)

func loadGame(dir, name string, langs []string) (*Game, error) {
	raw, err := ReadFile(dir, name)
	if err != nil {
		return nil, err
	}
	var g Game
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&g); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	if err := g.prepare(langs); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", name, err)
	}
	return &g, nil
}

func (g *Game) prepare(langs []string) error {
	text := func(where string, t Text, required bool) error {
		if len(t) == 0 {
			if required {
				return fmt.Errorf("%s: missing", where)
			}
			return nil
		}
		if m := t.missing(langs); len(m) > 0 {
			return fmt.Errorf("%s: missing translation for %v", where, m)
		}
		return nil
	}
	if err := text("title", g.Title, true); err != nil {
		return err
	}
	if err := text("intro", g.Intro, false); err != nil {
		return err
	}
	g.ArtSVG = map[string][]byte{}
	for name, src := range g.Art {
		if !gameID.MatchString(name) {
			return fmt.Errorf("art %q: names are lowercase letters, digits, - and _", name)
		}
		grid, err := pixel.Parse([]byte(src))
		if err != nil {
			return fmt.Errorf("art %q: %w", name, err)
		}
		g.ArtSVG[name] = grid.SVG("")
	}
	art := func(where, name string, required bool) error {
		if name == "" && !required {
			return nil
		}
		if _, ok := g.ArtSVG[name]; !ok {
			return fmt.Errorf("%s: no art named %q", where, name)
		}
		return nil
	}
	items := map[string]bool{}
	if len(g.Items) > 30 {
		return fmt.Errorf("at most 30 items")
	}
	for i, it := range g.Items {
		where := fmt.Sprintf("items[%d]", i)
		if !gameID.MatchString(it.ID) || items[it.ID] {
			return fmt.Errorf("%s: id %q is invalid or repeated", where, it.ID)
		}
		items[it.ID] = true
		if err := text(where+".name", it.Name, true); err != nil {
			return err
		}
		if err := art(where+".art", it.Art, true); err != nil {
			return err
		}
	}
	g.ByID = map[string]*Scene{}
	for i := range g.Scenes {
		sc := &g.Scenes[i]
		where := fmt.Sprintf("scene %q", sc.ID)
		if !gameID.MatchString(sc.ID) || g.ByID[sc.ID] != nil {
			return fmt.Errorf("scenes[%d]: id %q is invalid or repeated", i, sc.ID)
		}
		g.ByID[sc.ID] = sc
		if err := text(where+" text", sc.Text, true); err != nil {
			return err
		}
		if err := text(where+" title", sc.Title, false); err != nil {
			return err
		}
		if err := art(where+" art", sc.Art, false); err != nil {
			return err
		}
		if f := sc.Find; f != nil {
			if !items[f.Item] {
				return fmt.Errorf("%s: find names unknown item %q", where, f.Item)
			}
			if err := text(where+" find.text", f.Text, true); err != nil {
				return err
			}
			if err := text(where+" find.found", f.Found, true); err != nil {
				return err
			}
		}
		switch {
		case sc.Ending != nil:
			if len(sc.Choices) > 0 {
				return fmt.Errorf("%s: an ending has no choices", where)
			}
			if k := sc.Ending.Kind; k != "true" && k != "fine" && k != "dystopia" {
				return fmt.Errorf("%s: ending kind is true, fine or dystopia, got %q", where, k)
			}
			if err := text(where+" ending.title", sc.Ending.Title, true); err != nil {
				return err
			}
			g.Endings = append(g.Endings, sc)
		case len(sc.Choices) == 0:
			return fmt.Errorf("%s: needs choices or an ending", where)
		}
		for j, c := range sc.Choices {
			if err := text(fmt.Sprintf("%s choice %d", where, j+1), c.Text, true); err != nil {
				return err
			}
		}
	}
	if len(g.Endings) > 30 {
		return fmt.Errorf("at most 30 endings")
	}
	if g.ByID[g.Start] == nil {
		return fmt.Errorf("start %q is not a scene", g.Start)
	}
	for _, sc := range g.Scenes {
		for _, c := range sc.Choices {
			if g.ByID[c.To] == nil {
				return fmt.Errorf("scene %q: choice leads to unknown scene %q", sc.ID, c.To)
			}
		}
	}
	ach := map[string]bool{}
	for i := range g.Achievements {
		a := &g.Achievements[i]
		where := fmt.Sprintf("achievement %q", a.ID)
		if !gameID.MatchString(a.ID) || ach[a.ID] {
			return fmt.Errorf("achievements[%d]: id %q is invalid or repeated", i, a.ID)
		}
		ach[a.ID] = true
		if err := text(where+" title", a.Title, true); err != nil {
			return err
		}
		if err := text(where+" text", a.Text, true); err != nil {
			return err
		}
		set := 0
		for _, v := range []string{a.Item, a.Items, a.Ending, a.Endings} {
			if v != "" {
				set++
			}
		}
		switch {
		case set != 1:
			return fmt.Errorf("%s: set exactly one of item, items, ending, endings", where)
		case a.Item != "" && !items[a.Item]:
			return fmt.Errorf("%s: unknown item %q", where, a.Item)
		case a.Items != "" && a.Items != "all":
			return fmt.Errorf("%s: items must be \"all\"", where)
		case a.Ending != "" && (g.ByID[a.Ending] == nil || g.ByID[a.Ending].Ending == nil):
			return fmt.Errorf("%s: %q is not an ending", where, a.Ending)
		case a.Endings != "" && a.Endings != "all" && a.Endings != "true" && a.Endings != "fine" && a.Endings != "dystopia":
			return fmt.Errorf("%s: endings is all, true, fine or dystopia", where)
		}
	}
	// Every scene must be reachable, and every ending reachable from everywhere
	// reachable: no dead loops.
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, c := range g.ByID[id].Choices {
			walk(c.To)
		}
	}
	walk(g.Start)
	for _, sc := range g.Scenes {
		if !seen[sc.ID] {
			return fmt.Errorf("scene %q cannot be reached from the start", sc.ID)
		}
	}
	return nil
}

// ItemIndex returns the bit of an item in the game state, or -1.
func (g *Game) ItemIndex(id string) int {
	for i, it := range g.Items {
		if it.ID == id {
			return i
		}
	}
	return -1
}

// EndingIndex returns the bit of an ending scene in the game state, or -1.
func (g *Game) EndingIndex(id string) int {
	for i, sc := range g.Endings {
		if sc.ID == id {
			return i
		}
	}
	return -1
}
