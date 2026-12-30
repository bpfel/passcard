package content

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// Terms are what a Pass holder agrees to before seeing anything in Full, such
// as a confidentiality agreement.
type Terms struct {
	Title  Text   `yaml:"title"`
	Intro  Text   `yaml:"intro"`
	Points []Text `yaml:"points"` // numbered
	Notes  []Text `yaml:"notes"`  // paragraphs below the points
	Agree  Text   `yaml:"agree"`  // the button
	// KeepYears is how long the proof of an agreement is kept, from the day of
	// the agreement.
	KeepYears int `yaml:"keep_years"`
}

// Plain is the wording in one language as shown, kept as proof.
func (t *Terms) Plain(lang string) string {
	parts := []string{t.Title.In(lang), t.Intro.In(lang)}
	for i, p := range t.Points {
		parts = append(parts, fmt.Sprintf("%d. %s", i+1, p.In(lang)))
	}
	for _, n := range t.Notes {
		parts = append(parts, n.In(lang))
	}
	return strings.Join(append(parts, "["+t.Agree.In(lang)+"]"), "\n\n")
}

// Version changes with the wording in any language: then everyone is asked again.
func (t *Terms) Version(langs []string) string {
	h := sha256.New()
	for _, l := range slices.Sorted(slices.Values(langs)) {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00", l, t.Plain(l))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
