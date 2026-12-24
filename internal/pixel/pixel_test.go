package pixel

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

const sample = `# test
palette:
A #ff0000
B #00ff00
grid:
AAB.
.BBA
`

func TestParseAndRender(t *testing.T) {
	g, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if g.Width() != 4 || g.Height() != 2 {
		t.Fatalf("size %dx%d", g.Width(), g.Height())
	}
	svg := string(g.SVG("x <y>"))
	for _, want := range []string{`viewBox="0 0 4 2"`, `fill="#ff0000" d="M0 0h2v1h-2zM3 1h1v1h-1z"`, `<title>x &lt;y&gt;</title>`} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %q:\n%s", want, svg)
		}
	}
	img, err := png.Decode(bytes.NewReader(g.PNG(8, color.NRGBA{})))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, a := img.At(0, 2).RGBA(); r>>8 != 255 || a == 0 {
		t.Errorf("top-left pixel should be red")
	}
}

func TestParseErrors(t *testing.T) {
	for name, src := range map[string]string{
		"ragged":     "palette:\nA #000000\ngrid:\nAA\nA\n",
		"unknown":    "palette:\nA #000000\ngrid:\nAZ\n",
		"bad colour": "palette:\nA red\ngrid:\nA\n",
		"no header":  "AA\n",
		"empty":      "palette:\nA #000000\ngrid:\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
