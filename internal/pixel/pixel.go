// Package pixel reads text pixel grids and renders them as SVG or PNG.
//
// Grid format (the same as tools/pixel2svg.py):
//
//	# comment
//	palette:
//	H #5a3a24
//	grid:
//	..HH..
//
// '.' is transparent and every row has the same width.
package pixel

import (
	"bytes"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strconv"
	"strings"
)

// Grid is a parsed pixel image.
type Grid struct {
	Palette map[byte]color.NRGBA
	order   []byte // palette order, for stable output
	Rows    []string
}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Parse reads a grid file.
func Parse(src []byte) (*Grid, error) {
	g := &Grid{Palette: map[byte]color.NRGBA{}}
	mode := ""
	for n, raw := range strings.Split(string(src), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || (mode != "grid" && strings.HasPrefix(trimmed, "#")) {
			continue
		}
		if trimmed == "palette:" || trimmed == "grid:" {
			mode = strings.TrimSuffix(trimmed, ":")
			continue
		}
		switch mode {
		case "palette":
			key, col, _ := strings.Cut(trimmed, " ")
			col = strings.TrimSpace(col)
			if len(key) != 1 || key == "." || !hexColour.MatchString(col) {
				return nil, fmt.Errorf("line %d: palette entries look like 'H #5a3a24'", n+1)
			}
			v, _ := strconv.ParseUint(col[1:], 16, 32)
			if _, dup := g.Palette[key[0]]; !dup {
				g.order = append(g.order, key[0])
			}
			g.Palette[key[0]] = color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
		case "grid":
			g.Rows = append(g.Rows, line)
		default:
			return nil, fmt.Errorf("line %d: expected 'palette:' or 'grid:' first", n+1)
		}
	}
	if len(g.Rows) == 0 {
		return nil, fmt.Errorf("no grid rows")
	}
	w := len(g.Rows[0])
	for i, r := range g.Rows {
		if len(r) != w {
			return nil, fmt.Errorf("grid row %d is %d wide, expected %d", i, len(r), w)
		}
		for j := 0; j < len(r); j++ {
			if r[j] != '.' {
				if _, ok := g.Palette[r[j]]; !ok {
					return nil, fmt.Errorf("grid row %d: %q is not in the palette", i, r[j])
				}
			}
		}
	}
	return g, nil
}

// Width and Height of the grid in pixels.
func (g *Grid) Width() int  { return len(g.Rows[0]) }
func (g *Grid) Height() int { return len(g.Rows) }

// SVG renders the grid as a crisp SVG, one path per colour.
func (g *Grid) SVG(title string) []byte {
	var b bytes.Buffer
	w, h := g.Width(), g.Height()
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" shape-rendering="crispEdges">`, w, h, w, h)
	if title != "" {
		fmt.Fprintf(&b, "<title>%s</title>", html.EscapeString(title))
	}
	for _, key := range g.order {
		var d strings.Builder
		for y, row := range g.Rows {
			for x := 0; x < w; {
				if row[x] != key {
					x++
					continue
				}
				start := x
				for x < w && row[x] == key {
					x++
				}
				fmt.Fprintf(&d, "M%d %dh%dv1h-%dz", start, y, x-start, x-start)
			}
		}
		if d.Len() > 0 {
			c := g.Palette[key]
			fmt.Fprintf(&b, `<path fill="#%02x%02x%02x" d="%s"/>`, c.R, c.G, c.B, d.String())
		}
	}
	b.WriteString("</svg>\n")
	return b.Bytes()
}

// PNG renders the grid scaled up to size×size (nearest neighbour), centred
// on a square canvas filled with bg (transparent if bg.A == 0).
func (g *Grid) PNG(size int, bg color.NRGBA) []byte {
	w, h := g.Width(), g.Height()
	scale := size / max(w, h)
	if scale < 1 {
		scale = 1
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = bg.R, bg.G, bg.B, bg.A
	}
	ox, oy := (size-w*scale)/2, (size-h*scale)/2
	for y, row := range g.Rows {
		for x := 0; x < w; x++ {
			c, ok := g.Palette[row[x]]
			if !ok {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetNRGBA(ox+x*scale+dx, oy+y*scale+dy, c)
				}
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// At returns the colour at (x, y) and whether it is opaque.
func (g *Grid) At(x, y int) (color.NRGBA, bool) {
	c, ok := g.Palette[g.Rows[y][x]]
	return c, ok
}
