package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exampleDir = "../../example/content"

func TestLoadExample(t *testing.T) {
	p, err := Load(exampleDir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Owner.Name != "Jane Doe" {
		t.Errorf("name = %q", p.Owner.Name)
	}
	if got := p.Owner.Headline.In("de"); !strings.Contains(got, "Systemingenieurin") {
		t.Errorf("de headline = %q", got)
	}
	if len(p.AvatarSVG) == 0 {
		t.Error("avatar not loaded")
	}
	edu := p.CV[1].Entries[0]
	if edu.Title.In("de") != "MSc Mechanical Engineering" {
		t.Errorf("plain-string Text should apply to every language, got %q", edu.Title.In("de"))
	}
	if edu.From != (YearMonth{Year: 2017}) {
		t.Errorf("year-only date = %+v", edu.From)
	}
}

// write creates a content dir holding profile.yaml (and avatar.svg if given).
func write(t *testing.T, profile string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProfileFile), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const minimal = `
languages: [en, de]
owner:
  name: A
  headline: { en: x, de: y }
`

func TestLoadMinimal(t *testing.T) {
	if _, err := Load(write(t, minimal)); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]struct{ yaml, want string }{
		"unknown field": {minimal + "owner_typo: 1\n", "owner_typo"},
		"missing translation": {`
languages: [en, de]
owner: { name: A, headline: { en: only english } }
`, "missing translation for de"},
		"unsupported language": {`
languages: [en, xx]
owner: { name: A, headline: h }
`, `"xx" is not supported`},
		"no name": {`
languages: [en]
owner: { headline: h }
`, "owner.name: required"},
		"http link":                        {minimal + "links: [{ label: L, url: 'http://example.com' }]\n", "absolute https URL"},
		"highlight_from without highlight": {minimal + "cv: [{ title: T, entries: [{ title: E, from: 2020, highlight_from: 2019 }] }]\n", "needs highlight"},
		"highlight_from after from":        {minimal + "cv: [{ title: T, entries: [{ title: E, from: 2020, highlight: true, highlight_from: 2021 }] }]\n", "is after from"},
		"extra without page":               {minimal + "extras: [{ id: toy, title: T }]\n", "extras/toy/index.html"},
		"extra bad id":                     {minimal + "extras: [{ id: ../x, title: T }]\n", "extras[0].id"},
		"extra without title":              {minimal + "extras: [{ id: toy }]\n", "extras[0].title"},
		"public CV":                        {minimal + "extras: [{ id: toy, title: T, cv: true, public: true }]\n", "cannot be public"},
		"two CVs":                          {minimal + "extras: [{ id: a, title: T, cv: true }, { id: b, title: T, cv: true }]\n", "only one extra"},
		"javascript link":                  {minimal + "links: [{ label: L, url: 'javascript:alert(1)' }]\n", "absolute https URL"},
		"avatar traversal": {`
languages: [en]
owner: { name: A, headline: h, avatar: ../secret.svg }
`, "plain file name"},
		"avatar not svg": {`
languages: [en]
owner: { name: A, headline: h, avatar: me.png }
`, ".txt pixel grid or an .svg"},
		"bad date": {minimal + `
cv:
  - title: T
    entries:
      - { title: E, from: 2025-13 }
`, "invalid month"},
		"end before start": {minimal + `
cv:
  - title: T
    entries:
      - { title: E, from: 2025-02, to: 2024-01 }
`, "is before from"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, c.yaml))
			if err == nil {
				t.Fatalf("expected an error containing %q", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not contain %q", err, c.want)
			}
		})
	}
}

func TestBefore(t *testing.T) {
	ym := func(s string) YearMonth { v, _ := ParseYearMonth(s); return v }
	if !ym("2024-01").Before(ym("2024-02")) || ym("2024-02").Before(ym("2024-01")) {
		t.Error("month ordering")
	}
	if ym("2024").Before(ym("2024-05")) || ym("2024-05").Before(ym("2024")) {
		t.Error("year-only dates in the same year are not ordered")
	}
}

func TestCVPDFPerLanguage(t *testing.T) {
	load := func(cvPDF string) (*Profile, error) {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(exampleDir)); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "de.pdf"), []byte("%PDF- deutsch"), 0o600)
		b, _ := os.ReadFile(filepath.Join(dir, ProfileFile))
		s := strings.Replace(string(b), "cv_pdf: cv.pdf", "cv_pdf: "+cvPDF, 1)
		_ = os.WriteFile(filepath.Join(dir, ProfileFile), []byte(s), 0o600)
		return Load(dir)
	}
	p, err := load("{ en: cv.pdf, de: de.pdf }")
	if err != nil {
		t.Fatal(err)
	}
	if string(p.CVPDFBytes["de"]) != "%PDF- deutsch" || strings.Contains(string(p.CVPDFBytes["en"]), "deutsch") {
		t.Error("wrong PDF for a language")
	}
	if p, err = load("cv.pdf"); err != nil || len(p.CVPDFBytes["de"]) == 0 {
		t.Error("one PDF should serve every language", err)
	}
	for _, bad := range []string{"{ en: cv.pdf }", "{ en: cv.pdf, de: gone.pdf }", "profile.yaml"} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted cv_pdf: %s", bad)
		}
	}
}
