package content

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Text is a translatable string. In YAML it is either a plain string (the
// same in every language) or a map from language code to text.
type Text map[string]string

const anyLang = "*"

// UnmarshalYAML accepts a scalar or a language map.
func (t *Text) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		var s string
		if err := n.Decode(&s); err != nil {
			return err
		}
		*t = Text{anyLang: s}
		return nil
	case yaml.MappingNode:
		var m map[string]string
		if err := n.Decode(&m); err != nil {
			return err
		}
		*t = m
		return nil
	default:
		return fmt.Errorf("line %d: expected a string or a map of language to string", n.Line)
	}
}

// In returns the text in lang, falling back to the language-neutral value.
func (t Text) In(lang string) string {
	if s, ok := t[lang]; ok {
		return s
	}
	return t[anyLang]
}

func (t Text) missing(langs []string) []string {
	if _, ok := t[anyLang]; ok {
		return nil
	}
	var out []string
	for _, l := range langs {
		if strings.TrimSpace(t[l]) == "" {
			out = append(out, l)
		}
	}
	return out
}

// YearMonth is a CV date: "2025-02" or just "2014". Month 0 means year only.
type YearMonth struct {
	Year  int
	Month int
}

// UnmarshalYAML parses "YYYY" or "YYYY-MM".
func (ym *YearMonth) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected a date like 2025-02 or 2014", n.Line)
	}
	v, err := ParseYearMonth(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*ym = v
	return nil
}

// ParseYearMonth parses "YYYY" or "YYYY-MM".
func ParseYearMonth(s string) (YearMonth, error) {
	y, m, hasMonth := strings.Cut(strings.TrimSpace(s), "-")
	year, err := strconv.Atoi(y)
	if err != nil || len(y) != 4 {
		return YearMonth{}, fmt.Errorf("invalid date %q: want YYYY or YYYY-MM", s)
	}
	ym := YearMonth{Year: year}
	if hasMonth {
		month, err := strconv.Atoi(m)
		if err != nil || month < 1 || month > 12 {
			return YearMonth{}, fmt.Errorf("invalid month in %q", s)
		}
		ym.Month = month
	}
	return ym, nil
}

// IsZero reports whether the date is unset.
func (ym YearMonth) IsZero() bool { return ym.Year == 0 }

// Before reports whether ym is strictly earlier than other (year-only dates
// compare by year).
func (ym YearMonth) Before(other YearMonth) bool {
	if ym.Year != other.Year {
		return ym.Year < other.Year
	}
	if ym.Month == 0 || other.Month == 0 {
		return false
	}
	return ym.Month < other.Month
}
