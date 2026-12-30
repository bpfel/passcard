// Package content loads and validates the Owner's content directory.
//
// The content directory is private, belongs to one Owner and is mounted
// read-only into the container. The engine has no personal data of its own.
// The Profile type models everything, Public and Full alike. Never hand it
// to templates directly: package public projects the Public tier out of it.
package content

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bpfel/passcard/internal/pixel"
	"gopkg.in/yaml.v3"
)

// SupportedLanguages are the languages the engine has interface strings for.
var SupportedLanguages = []string{"en", "de"}

// Flags are the languages the engine has a flag for.
var Flags = []string{"de", "en", "fr", "it"}

// ProfileFile is the name of the main content file inside the content directory.
const ProfileFile = "profile.yaml"

// Profile is the whole content of one site.
type Profile struct {
	// Languages the site is offered in; the first one is the default.
	Languages []string  `yaml:"languages"`
	Owner     Owner     `yaml:"owner"`
	Links     []Link    `yaml:"links"`
	Spoken    []Spoken  `yaml:"spoken_languages"`
	CV        []Section `yaml:"cv"`
	// NotFoundNote optionally replaces the text of the "not found" page.
	NotFoundNote Text `yaml:"notfound_note"`
	// Extras are the Owner's own pages, see docs/extras.md.
	Extras []Extra `yaml:"extras"`
	// Contact is never shown on Public pages: it feeds Full and Contact Cards.
	Contact Contact `yaml:"contact"`
	// CVPDF is a file in the content directory, offered for download in Full:
	// one for every language, or one each.
	CVPDF Text `yaml:"cv_pdf"`
	// CVPDFName is the download's file name (default "CV.pdf").
	CVPDFName Text `yaml:"cv_pdf_name"`

	// AvatarSVG holds the avatar as SVG, read or rendered at load time.
	AvatarSVG []byte `yaml:"-"`
	// PhotoBytes holds the Owner's photo, read at load time.
	PhotoBytes []byte `yaml:"-"`
	// AvatarGrid is set when the avatar is a pixel grid (needed for app icons).
	AvatarGrid *pixel.Grid `yaml:"-"`
	// CVPDFBytes holds the CV PDF by language, read at load time.
	CVPDFBytes map[string][]byte `yaml:"-"`
}

// Contact holds the Owner's contact details.
type Contact struct {
	GivenName  string `yaml:"given_name"`
	FamilyName string `yaml:"family_name"`
	// PrivacyEmail is published only in the privacy notice.
	PrivacyEmail string         `yaml:"privacy_email"`
	Private      PrivateContact `yaml:"private"`
	Work         *WorkContact   `yaml:"work"`
}

// PrivateContact is shown in Full and optionally put on Contact Cards.
type PrivateContact struct {
	Mobile string `yaml:"mobile"`
	Email  string `yaml:"email"`
}

// WorkContact is the employer block of a Contact Card.
type WorkContact struct {
	Org     string   `yaml:"org"`
	Title   string   `yaml:"title"`
	Phone   string   `yaml:"phone"`
	Email   string   `yaml:"email"`
	Address *Address `yaml:"address"`
}

// Address is a postal address.
type Address struct {
	Street   string `yaml:"street"`
	Postcode string `yaml:"postcode"`
	City     string `yaml:"city"`
	Country  string `yaml:"country"`
}

// Names returns given and family name, derived from owner.name if not set.
func (p *Profile) Names() (given, family string) {
	given, family = p.Contact.GivenName, p.Contact.FamilyName
	if given == "" && family == "" {
		parts := strings.Fields(p.Owner.Name)
		if len(parts) > 0 {
			family = parts[len(parts)-1]
			given = strings.Join(parts[:len(parts)-1], " ")
		}
	}
	return given, family
}

// Owner describes the person the site is about.
type Owner struct {
	Name     string `yaml:"name"`
	Nickname string `yaml:"nickname"`
	Headline Text   `yaml:"headline"`
	Location Text   `yaml:"location"`
	Bio      Text   `yaml:"bio"`
	// Avatar is a file name inside the content directory: a pixel grid
	// (.txt, preferred: also used for app icons) or an .svg.
	Avatar string `yaml:"avatar"`
	// Photo is a .jpg, .png or .webp inside the content directory. It takes the
	// avatar's place on the Card in Full and is never Public.
	Photo string `yaml:"photo"`
}

// Link is an outbound link shown in the footer of public pages.
type Link struct {
	Label string `yaml:"label"`
	URL   string `yaml:"url"`
}

// Icon names the built-in icon for the link's site, or "" to show the label.
func (l Link) Icon() string {
	u, err := url.Parse(l.URL)
	if err != nil {
		return ""
	}
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "linkedin.com":
		return "linkedin"
	case "github.com":
		return "github"
	}
	return ""
}

// Spoken is a spoken language and its level.
type Spoken struct {
	Name  Text `yaml:"name"`
	Level Text `yaml:"level"`
	// Flag shows a flag instead of the name on the Card: one of Flags.
	Flag string `yaml:"flag"`
}

// Section groups CV entries, e.g. "Experience" or "Education".
type Section struct {
	Title   Text    `yaml:"title"`
	Entries []Entry `yaml:"entries"`
}

// Entry is one station of the CV.
type Entry struct {
	Title   Text       `yaml:"title"`
	Org     string     `yaml:"org"`
	URL     string     `yaml:"url"` // optional https link, e.g. to a project
	Place   Text       `yaml:"place"`
	From    YearMonth  `yaml:"from"`
	To      *YearMonth `yaml:"to"` // nil means ongoing
	Summary Text       `yaml:"summary"`
	// Highlight marks the entry as one of the few stations shown on the Card.
	Highlight bool `yaml:"highlight"`
	// HighlightFrom replaces From on the Card, e.g. to show the whole time at
	// an employer rather than only in the current role.
	HighlightFrom YearMonth `yaml:"highlight_from"`
	// Details are Full only: never part of the Public projection.
	Details []Text `yaml:"details"`
}

// ExtrasDir is the directory inside the content directory that holds one
// directory per extra.
const ExtrasDir = "extras"

// Extra is a self-contained set of static pages the Owner adds to their site.
type Extra struct {
	ID    string `yaml:"id"`    // directory name and part of the address
	Title Text   `yaml:"title"` // label of its button on the Card
	// Verb, Text and Image fill the extra's tile on a Pass holder's Card: one
	// word ("Play"), a sentence, and a picture among the extra's own files.
	Verb  Text   `yaml:"verb"`
	Text  Text   `yaml:"text"`
	Image string `yaml:"image"`
	// Public extras are open to everyone; the others need a Pass.
	Public bool `yaml:"public"`
	// CV makes this extra the interactive CV: its button on the Card replaces
	// the one to the built-in CV page, which stays at its address.
	CV bool `yaml:"cv"`
	// Dir is the extra's directory on disk, set at load time.
	Dir string `yaml:"-"`
}

var extraID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)

// Load reads and validates the content directory.
func Load(dir string) (*Profile, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ProfileFile))
	if err != nil {
		return nil, fmt.Errorf("read content: %w", err)
	}
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // a typo in a field name is an error, not silently ignored
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ProfileFile, err)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", ProfileFile, err)
	}
	if p.Owner.Avatar != "" {
		if err := p.readAvatar(dir); err != nil {
			return nil, err
		}
	}
	if p.Owner.Photo != "" {
		if err := p.readPhoto(dir); err != nil {
			return nil, err
		}
	}
	if err := p.readCVPDF(dir); err != nil {
		return nil, err
	}
	for i := range p.Extras {
		x := &p.Extras[i]
		x.Dir = filepath.Join(dir, ExtrasDir, x.ID)
		if fi, err := os.Stat(filepath.Join(x.Dir, "index.html")); err != nil || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("extra %q: needs a file %s/%s/index.html", x.ID, ExtrasDir, x.ID)
		}
		if x.Image != "" {
			if _, err := readInside(x.Dir, x.Image); err != nil {
				return nil, fmt.Errorf("extra %q: image: %w", x.ID, err)
			}
		}
	}
	return &p, nil
}

// readCVPDF reads the CV PDF of every language, if there is one.
func (p *Profile) readCVPDF(dir string) error {
	if len(p.CVPDF) == 0 {
		return nil
	}
	if len(p.CVPDFName) == 0 {
		p.CVPDFName = Text{anyLang: "CV.pdf"}
	}
	for field, t := range map[string]Text{"cv_pdf": p.CVPDF, "cv_pdf_name": p.CVPDFName} {
		if missing := t.missing(p.Languages); len(missing) > 0 {
			return fmt.Errorf("%s: missing for %s", field, strings.Join(missing, ", "))
		}
	}
	p.CVPDFBytes = map[string][]byte{}
	for _, lang := range p.Languages {
		b, err := ReadFile(dir, p.CVPDF.In(lang))
		if err != nil {
			return fmt.Errorf("cv_pdf: %w", err)
		}
		if !bytes.HasPrefix(b, []byte("%PDF-")) {
			return fmt.Errorf("cv_pdf %q is not a PDF", p.CVPDF.In(lang))
		}
		p.CVPDFBytes[lang] = b
	}
	return nil
}

func (p *Profile) readAvatar(dir string) error {
	name := p.Owner.Avatar
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".txt" && ext != ".svg" {
		return fmt.Errorf("owner.avatar must be a .txt pixel grid or an .svg file, got %q", name)
	}
	b, err := ReadFile(dir, name)
	if err != nil {
		return fmt.Errorf("owner.avatar: %w", err)
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt":
		g, err := pixel.Parse(b)
		if err != nil {
			return fmt.Errorf("avatar %q: %w", name, err)
		}
		p.AvatarGrid, p.AvatarSVG = g, g.SVG(p.Owner.Name)
	case ".svg":
		if !bytes.Contains(b, []byte("<svg")) {
			return fmt.Errorf("avatar %q is not an SVG", name)
		}
		p.AvatarSVG = b
	default:
		return fmt.Errorf("owner.avatar must be a .txt pixel grid or an .svg file, got %q", name)
	}
	return nil
}

func (p *Profile) readPhoto(dir string) error {
	switch strings.ToLower(filepath.Ext(p.Owner.Photo)) {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return fmt.Errorf("owner.photo must be a .jpg, .png or .webp file, got %q", p.Owner.Photo)
	}
	b, err := readInside(dir, p.Owner.Photo)
	if err != nil {
		return fmt.Errorf("owner.photo: %w", err)
	}
	p.PhotoBytes = b
	return nil
}

// readInside reads a file anywhere below dir. Nothing leads out of it, not
// even a symlink.
func readInside(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(name)
}

// ReadFile reads a file that must sit directly in the content directory.
func ReadFile(dir, name string) ([]byte, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return nil, fmt.Errorf("must be a plain file name inside the content directory, got %q", name)
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return b, nil
}

func (p *Profile) validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if len(p.Languages) == 0 {
		add("languages: at least one language is required")
	}
	seen := map[string]bool{}
	for _, l := range p.Languages {
		if !isSupported(l) {
			add("languages: %q is not supported (supported: %s)", l, strings.Join(SupportedLanguages, ", "))
		}
		if seen[l] {
			add("languages: %q is listed twice", l)
		}
		seen[l] = true
	}

	text := func(where string, t Text, required bool) {
		if t == nil {
			if required {
				add("%s: required", where)
			}
			return
		}
		if missing := t.missing(p.Languages); len(missing) > 0 {
			add("%s: missing translation for %s", where, strings.Join(missing, ", "))
		}
	}

	if strings.TrimSpace(p.Owner.Name) == "" {
		add("owner.name: required")
	}
	text("owner.headline", p.Owner.Headline, true)
	text("owner.location", p.Owner.Location, false)
	text("owner.bio", p.Owner.Bio, false)

	text("notfound_note", p.NotFoundNote, false)

	for i, l := range p.Links {
		where := fmt.Sprintf("links[%d]", i)
		if strings.TrimSpace(l.Label) == "" {
			add("%s.label: required", where)
		}
		u, err := url.Parse(l.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			add("%s.url: must be an absolute https URL, got %q", where, l.URL)
		}
	}
	for i, s := range p.Spoken {
		text(fmt.Sprintf("spoken_languages[%d].name", i), s.Name, true)
		text(fmt.Sprintf("spoken_languages[%d].level", i), s.Level, false)
		if s.Flag != "" && !slices.Contains(Flags, s.Flag) {
			add("spoken_languages[%d].flag: %q is not supported (supported: %s)", i, s.Flag, strings.Join(Flags, ", "))
		}
	}
	for i, s := range p.CV {
		text(fmt.Sprintf("cv[%d].title", i), s.Title, true)
		for j, e := range s.Entries {
			where := fmt.Sprintf("cv[%d].entries[%d]", i, j)
			text(where+".title", e.Title, true)
			text(where+".place", e.Place, false)
			text(where+".summary", e.Summary, false)
			for k, d := range e.Details {
				text(fmt.Sprintf("%s.details[%d]", where, k), d, true)
			}
			if e.From.IsZero() {
				add("%s.from: required", where)
			}
			if e.URL != "" {
				if u, err := url.Parse(e.URL); err != nil || u.Scheme != "https" || u.Host == "" {
					add("%s.url: must be an absolute https URL, got %q", where, e.URL)
				}
			}
			if !e.HighlightFrom.IsZero() {
				if !e.Highlight {
					add("%s.highlight_from: needs highlight: true", where)
				}
				if e.From.Before(e.HighlightFrom) {
					add("%s.highlight_from: is after from", where)
				}
			}
			if e.To != nil && e.To.Before(e.From) {
				add("%s.to: is before from", where)
			}
		}
	}
	ids, cvs := map[string]bool{}, 0
	for i, x := range p.Extras {
		where := fmt.Sprintf("extras[%d]", i)
		if !extraID.MatchString(x.ID) {
			add("%s.id: use up to 30 lowercase letters, digits and dashes, got %q", where, x.ID)
		}
		if ids[x.ID] {
			add("%s.id: %q is used twice", where, x.ID)
		}
		ids[x.ID] = true
		text(where+".title", x.Title, true)
		text(where+".verb", x.Verb, false)
		text(where+".text", x.Text, false)
		if x.CV {
			if cvs++; cvs > 1 {
				add("%s.cv: only one extra can be the interactive CV", where)
			}
			if x.Public {
				add("%s.cv: the CV is for Pass holders, so it cannot be public", where)
			}
		}
	}
	if pe := p.Contact.PrivacyEmail; pe != "" && !strings.Contains(pe, "@") {
		add("contact.privacy_email: not an email address")
	}
	return errors.Join(errs...)
}

func isSupported(lang string) bool {
	for _, s := range SupportedLanguages {
		if s == lang {
			return true
		}
	}
	return false
}
