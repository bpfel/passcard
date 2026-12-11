// Package share builds what the Owner hands over in person: Contact Cards
// (vCard 3.0) and QR codes.
package share

import (
	"bytes"
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// Address is a postal address.
type Address struct {
	Street, Postcode, City, Country string
}

// Work is the employer block of a Contact Card.
type Work struct {
	Org, Title, Phone, Email string
	Address                  *Address
}

// Contact is everything one Contact Card may contain.
type Contact struct {
	FullName, Given, Family string
	Mobile, Email           string // private; empty means left out
	Work                    *Work  // nil means left out
	URL                     string
}

// VCard renders a vCard 3.0, which phones read reliably from a QR code.
func VCard(c Contact) string {
	var b strings.Builder
	line := func(k, v string) { fmt.Fprintf(&b, "%s:%s\r\n", k, v) }
	line("BEGIN", "VCARD")
	line("VERSION", "3.0")
	line("N", esc(c.Family)+";"+esc(c.Given)+";;;")
	line("FN", esc(c.FullName))
	if c.Mobile != "" {
		line("TEL;TYPE=CELL", compactPhone(c.Mobile))
	}
	if c.Email != "" {
		line("EMAIL;TYPE=INTERNET,HOME", esc(c.Email))
	}
	if w := c.Work; w != nil {
		if w.Org != "" {
			line("ORG", esc(w.Org))
		}
		if w.Title != "" {
			line("TITLE", esc(w.Title))
		}
		if w.Phone != "" {
			line("TEL;TYPE=WORK,VOICE", compactPhone(w.Phone))
		}
		if w.Email != "" {
			line("EMAIL;TYPE=INTERNET,WORK", esc(w.Email))
		}
		if a := w.Address; a != nil {
			line("ADR;TYPE=WORK", ";;"+esc(a.Street)+";"+esc(a.City)+";;"+esc(a.Postcode)+";"+esc(a.Country))
		}
	}
	if c.URL != "" {
		line("URL", esc(c.URL))
	}
	line("END", "VCARD")
	return b.String()
}

// esc escapes vCard text values.
func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, ",", `\,`, ";", `\;`, "\n", `\n`, "\r", "").Replace(s)
}

func compactPhone(p string) string {
	p = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(p)
	if strings.HasPrefix(p, "00") {
		p = "+" + p[2:]
	}
	return p
}

// QRSVG renders data as a QR code SVG with a quiet zone, scaled by CSS.
func QRSVG(data string) ([]byte, error) {
	q, err := qrcode.New(data, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	q.DisableBorder = true
	bits := q.Bitmap()
	n := len(bits)
	const quiet = 4
	size := n + 2*quiet
	var path strings.Builder
	for y, row := range bits {
		for x := 0; x < n; {
			if !row[x] {
				x++
				continue
			}
			start := x
			for x < n && row[x] {
				x++
			}
			fmt.Fprintf(&path, "M%d %dh%dv1h-%dz", start+quiet, y+quiet, x-start, x-start)
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR code">`, size, size)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="%s"/></svg>`, size, size, path.String())
	return b.Bytes(), nil
}
