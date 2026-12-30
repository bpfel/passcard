// Package full projects the Full tier: everything Public has, plus contact
// details and CV entry details. Only Pass holders ever get these views.
package full

import (
	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/public"
)

// Card is the Full view of the Card page.
type Card struct {
	public.Card
	HasPhoto    bool
	PhonePhoto  bool // there is one in 4:5 for phones
	HasPDF      bool // the CV is a download, not a page
	HolderLabel string
}

// Contact is how to reach the Owner, shown beside the contact form.
type Contact struct {
	Mobile, Email string
	Work          *content.WorkContact
}

// NewContact builds the contact details.
func NewContact(p *content.Profile) *Contact {
	return &Contact{Mobile: p.Contact.Private.Mobile, Email: p.Contact.Private.Email, Work: p.Contact.Work}
}

// CV is the Full view of the CV page.
type CV struct {
	Name     string
	Headline string
	Sections []Section
	Spoken   []public.Spoken
}

// Section is a Full CV section.
type Section struct {
	Title   string
	Entries []Entry
}

// Entry is a Full CV entry: the Public entry plus details.
type Entry struct {
	public.Entry
	Details []string
}

// NewCard builds the Full Card in lang for the holder of a Pass.
func NewCard(p *content.Profile, lang, holder string) Card {
	return Card{
		Card:        public.NewCard(p, lang),
		HasPhoto:    len(p.PhotoBytes) > 0,
		PhonePhoto:  len(p.PhotoPhoneBytes) > 0,
		HasPDF:      len(p.CVPDFBytes[lang]) > 0,
		HolderLabel: holder,
	}
}

// NewCV builds the Full CV in lang.
func NewCV(p *content.Profile, lang string) CV {
	pub := public.NewCV(p, lang)
	cv := CV{Name: pub.Name, Headline: pub.Headline, Spoken: pub.Spoken}
	for i, s := range p.CV {
		sec := Section{Title: pub.Sections[i].Title}
		for j, e := range s.Entries {
			fe := Entry{Entry: pub.Sections[i].Entries[j]}
			for _, d := range e.Details {
				fe.Details = append(fe.Details, d.In(lang))
			}
			sec.Entries = append(sec.Entries, fe)
		}
		cv.Sections = append(cv.Sections, sec)
	}
	return cv
}
