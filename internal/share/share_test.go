package share

import (
	"strings"
	"testing"
)

func TestVCard(t *testing.T) {
	v := VCard(Contact{
		FullName: "Jane Doe", Given: "Jane", Family: "Doe",
		Mobile: "0041 79 123 45 67",
		Work: &Work{Org: "Example; Corp", Title: "Lead, Systems", Phone: "+41 31 000 00 00",
			Address: &Address{Street: "Main 1", Postcode: "3000", City: "Bern", Country: "CH"}},
		URL: "https://card.example.org/",
	})
	for _, want := range []string{
		"BEGIN:VCARD\r\nVERSION:3.0\r\n", "N:Doe;Jane;;;\r\n", "FN:Jane Doe\r\n",
		"TEL;TYPE=CELL:+41791234567\r\n", `ORG:Example\; Corp`, `TITLE:Lead\, Systems`,
		"ADR;TYPE=WORK:;;Main 1;Bern;;3000;CH\r\n", "URL:https://card.example.org/\r\n", "END:VCARD\r\n",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("vCard lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "EMAIL") {
		t.Error("email was left out and must not appear")
	}
	if min := VCard(Contact{FullName: "J D", Family: "D", Given: "J"}); strings.Contains(min, "TEL") || strings.Contains(min, "ORG") {
		t.Errorf("minimal card has extra fields:\n%s", min)
	}
}

func TestQRSVG(t *testing.T) {
	svg, err := QRSVG("https://card.example.org/")
	if err != nil {
		t.Fatal(err)
	}
	s := string(svg)
	if !strings.HasPrefix(s, "<svg") || !strings.Contains(s, `fill="#000"`) || strings.Contains(s, "<script") {
		t.Errorf("unexpected QR SVG: %.200s", s)
	}
}
