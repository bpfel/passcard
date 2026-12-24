// Package public projects the Public tier out of the content.
//
// This is the only path from content to the pages anyone can see. The types
// here have no field for Full-only data (such as CV entry details), so a
// template rendering them cannot leak Full content, even by mistake.
package public

import (
	"fmt"

	"github.com/bpfel/passcard/internal/content"
)

// Card is the Public view of the Card page.
type Card struct {
	Name       string
	Nickname   string
	Headline   string
	Location   string
	Bio        string
	HasAvatar  bool
	Highlights []Entry
	Spoken     []Spoken
}

// CV is the CV without its details: titles, places and periods with a one-line
// summary each. Only the Full tier shows it (see package full).
type CV struct {
	Name     string
	Headline string
	Sections []Section
	Spoken   []Spoken
}

// Section is a Public CV section.
type Section struct {
	Title   string
	Entries []Entry
}

// Entry is a Public CV entry.
type Entry struct {
	Title   string
	Org     string
	Place   string
	Period  string
	Summary string
	URL     string
}

// Spoken is a Public spoken language.
type Spoken struct {
	Name  string
	Level string
	Flag  string
}

// NewCard builds the Public Card in lang.
func NewCard(p *content.Profile, lang string) Card {
	c := Card{
		Name:      p.Owner.Name,
		Nickname:  p.Owner.Nickname,
		Headline:  p.Owner.Headline.In(lang),
		Location:  p.Owner.Location.In(lang),
		Bio:       p.Owner.Bio.In(lang),
		HasAvatar: len(p.AvatarSVG) > 0,
		Spoken:    spoken(p, lang),
	}
	for _, s := range p.CV {
		for _, e := range s.Entries {
			if e.Highlight {
				if !e.HighlightFrom.IsZero() {
					e.From = e.HighlightFrom
				}
				c.Highlights = append(c.Highlights, entry(e, lang))
			}
		}
	}
	return c
}

// NewCV builds the Public CV in lang.
func NewCV(p *content.Profile, lang string) CV {
	cv := CV{
		Name:     p.Owner.Name,
		Headline: p.Owner.Headline.In(lang),
		Spoken:   spoken(p, lang),
	}
	for _, s := range p.CV {
		sec := Section{Title: s.Title.In(lang)}
		for _, e := range s.Entries {
			sec.Entries = append(sec.Entries, entry(e, lang))
		}
		cv.Sections = append(cv.Sections, sec)
	}
	return cv
}

func entry(e content.Entry, lang string) Entry {
	return Entry{
		Title:   e.Title.In(lang),
		Org:     e.Org,
		Place:   e.Place.In(lang),
		Period:  Period(e.From, e.To, lang),
		Summary: e.Summary.In(lang),
		URL:     e.URL,
	}
}

func spoken(p *content.Profile, lang string) []Spoken {
	out := make([]Spoken, 0, len(p.Spoken))
	for _, s := range p.Spoken {
		out = append(out, Spoken{Name: s.Name.In(lang), Level: s.Level.In(lang), Flag: s.Flag})
	}
	return out
}

var months = map[string][12]string{
	"en": {"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	"de": {"Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sept.", "Okt.", "Nov.", "Dez."},
}

var ongoing = map[string]string{"en": "today", "de": "heute"}

// Period formats a CV date range, e.g. "Feb 2025 – today".
func Period(from content.YearMonth, to *content.YearMonth, lang string) string {
	end := ongoing[lang]
	if end == "" {
		end = ongoing["en"]
	}
	if to != nil {
		end = date(*to, lang)
	}
	start := date(from, lang)
	if start == end {
		return start
	}
	return start + " – " + end
}

func date(ym content.YearMonth, lang string) string {
	if ym.Month == 0 {
		return fmt.Sprint(ym.Year)
	}
	names, ok := months[lang]
	if !ok {
		names = months["en"]
	}
	return fmt.Sprintf("%s %d", names[ym.Month-1], ym.Year)
}
