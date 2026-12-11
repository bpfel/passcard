package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGameValidation(t *testing.T) {
	art := "art:\n  a: |\n    palette:\n    X #000000\n    grid:\n    X\n"
	base := "title: T\nstart: s\n"
	for name, tc := range map[string]struct{ src, err string }{
		"ok":             {base + "scenes:\n  - id: s\n    text: t\n    ending: {kind: fine, title: E}\n", ""},
		"unknown to":     {base + "scenes:\n  - id: s\n    text: t\n    choices: [{text: c, to: x}]\n", "unknown scene"},
		"no way out":     {base + "scenes:\n  - id: s\n    text: t\n", "needs choices"},
		"bad kind":       {base + "scenes:\n  - id: s\n    text: t\n    ending: {kind: sad, title: E}\n", "ending kind"},
		"unreachable":    {base + "scenes:\n  - id: s\n    text: t\n    ending: {kind: fine, title: E}\n  - id: z\n    text: t\n    ending: {kind: fine, title: E}\n", "cannot be reached"},
		"missing art":    {base + "scenes:\n  - id: s\n    art: nope\n    text: t\n    ending: {kind: fine, title: E}\n", "no art"},
		"bad item":       {base + "scenes:\n  - id: s\n    text: t\n    find: {item: x, text: f, found: g}\n    ending: {kind: fine, title: E}\n", "unknown item"},
		"typo field":     {base + "scenes:\n  - id: s\n    txt: t\n", "field txt not found"},
		"missing lang":   {base + "scenes:\n  - id: s\n    text: {en: only}\n    ending: {kind: fine, title: E}\n", "translation"},
		"ach two conds":  {base + "items:\n  - {id: i, name: I, art: a}\n" + art + "scenes:\n  - id: s\n    text: t\n    ending: {kind: fine, title: E}\nachievements:\n  - {id: x, title: X, text: Y, items: all, endings: all}\n", "exactly one"},
		"ach bad ending": {base + "scenes:\n  - id: s\n    text: t\n    ending: {kind: fine, title: E}\nachievements:\n  - {id: x, title: X, text: Y, ending: nope}\n", "not an ending"},
		"ach ok":         {base + "scenes:\n  - id: s\n    text: t\n    ending: {kind: fine, title: E}\nachievements:\n  - {id: x, title: X, text: Y, endings: dystopia}\n", ""},
		"art and items":  {base + art + "items:\n  - {id: i, name: I, art: a}\nscenes:\n  - id: s\n    art: a\n    text: t\n    find: {item: i, text: f, found: g}\n    ending: {kind: \"true\", title: E}\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "game.yaml", tc.src)
			_, err := loadGame(dir, "game.yaml", []string{"en", "de"})
			if tc.err == "" && err != nil {
				t.Fatal(err)
			}
			if tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("want error with %q, got %v", tc.err, err)
			}
		})
	}
}

func writeFile(t *testing.T, dir, name, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}
