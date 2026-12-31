package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

// extraLink is an extra on the Card: a button, or the tile of the interactive CV.
type extraLink struct {
	Title, Href string
	Image       string // address of the tile's picture
}

func newExtraLink(lang string, x content.Extra) extraLink {
	l := extraLink{Title: x.Title.In(lang), Href: extraPath(lang, x.ID)}
	if x.Image != "" {
		l.Image = l.Href + x.Image
	}
	return l
}

// extraLinks lists the extras this visitor may open, except the interactive
// CV, which has its own tile.
func (s *Server) extraLinks(lang string, holder bool) []extraLink {
	var out []extraLink
	for _, x := range s.profile.Extras {
		if !x.CV && (x.Public || holder) {
			out = append(out, newExtraLink(lang, x))
		}
	}
	return out
}

// cvExtra is the extra that serves as the interactive CV, or nil: then there is
// only the built-in CV page.
func (s *Server) cvExtra(lang string, holder bool) *extraLink {
	for _, x := range s.profile.Extras {
		if x.CV && holder {
			l := newExtraLink(lang, x)
			return &l
		}
	}
	return nil
}

func extraPath(lang, id string) string { return "/" + lang + "/x/" + id + "/" }

func (s *Server) extraRoutes(mux *http.ServeMux) error {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.notFound(w, r, s.pathLang(r))
	})
	for _, x := range s.profile.Extras {
		root, err := os.OpenRoot(x.Dir) // keeps symlinks from leading out of the directory
		if err != nil {
			return err
		}
		version, err := extraVersion(root.FS())
		if err != nil {
			return err
		}
		for _, lang := range s.profile.Languages {
			mux.HandleFunc("GET "+extraPath(lang, x.ID)+"{file...}", s.extra(lang, x, root.FS()))
			mux.HandleFunc("POST "+extraPath(lang, x.ID)+"event", s.extraEvent(x))
			mux.HandleFunc("GET "+extraPath(lang, x.ID)+"visitor", s.extraVisitor)
			mux.HandleFunc("GET "+extraPath(lang, x.ID)+"version", extraVersionHandler(version))
		}
	}
	return nil
}

// extraCSP lets an extra run its own scripts, but keeps it apart from the rest
// of the site: it can load and call only its own address, cannot submit forms,
// and cannot open or frame other pages (such as the Owner app).
func (s *Server) extraCSP(lang string, x content.Extra) string {
	own := s.cfg.Origin() + extraPath(lang, x.ID)
	sandbox := "allow-scripts allow-same-origin"
	if x.CV {
		sandbox += " allow-downloads" // it links to the PDF
	}
	return "default-src 'none'; script-src " + own + "; style-src " + own + "; img-src " + own + " data:; " +
		"font-src " + own + "; media-src " + own + "; connect-src " + own + "; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'; sandbox " + sandbox
}

func (s *Server) extra(lang string, x content.Extra, files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var h *store.Holder
		serve := func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("file")
			page := name == ""
			if page {
				name = "index.html"
			}
			if fi, err := fs.Stat(files, name); err != nil || !fi.Mode().IsRegular() || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
				s.notFound(w, r, lang)
				return
			}
			w.Header().Set("Content-Security-Policy", s.extraCSP(lang, x))
			w.Header().Set("Cache-Control", "private, no-cache")
			if page {
				s.countView(r, x.ID, lang, h != nil)
				if h != nil {
					s.record(r, h, "extra", x.ID+": opened")
				}
			}
			http.ServeFileFS(w, r, files, name)
		}
		if x.Public {
			w.Header().Set("Vary", "Cookie")
			h = s.holder(r)
			serve(w, r)
			return
		}
		s.holdersOnly(lang, func(w http.ResponseWriter, r *http.Request, holder *store.Holder) {
			h = holder
			serve(w, r)
		})(w, r)
	}
}

// extraVisitor tells an extra whose Pass is looking at it: the label the
// visitor also sees on the Card, and the company. Empty without a Pass, or if
// the Owner left them empty.
func (s *Server) extraVisitor(w http.ResponseWriter, r *http.Request) {
	v := struct {
		Label   string `json:"label"`
		Company string `json:"company"`
	}{}
	if h := s.holder(r); h != nil {
		v.Label, v.Company = h.Pass.Label, h.Pass.Company
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Vary", "Cookie")
	_ = json.NewEncoder(w).Encode(v)
}

// extraVersion is a fingerprint of an extra's files as the server found them
// at startup: their names and contents. A deploy that changes any file
// changes it; a restart without changes keeps it.
func extraVersion(files fs.FS) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := files.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, _ = io.WriteString(h, name+"\x00")
		_, err = io.Copy(h, f)
		return err
	})
	return hex.EncodeToString(h.Sum(nil)[:8]), err
}

// extraVersionHandler lets an open extra ask whether it is still current, so
// it can offer to reload after a deploy. See docs/extras.md.
func extraVersionHandler(version string) http.HandlerFunc {
	body := []byte(`{"version":"` + version + `"}` + "\n")
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}

var extraEventName = regexp.MustCompile(`^[a-z0-9][a-z0-9:_-]{0,59}$`)

// extraEvent lets an extra add a line to the log of the visitor's Pass, such
// as "finished:level-1". Visitors without a Pass are not logged.
func (s *Server) extraEvent(x content.Extra) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100))
		if err != nil || !extraEventName.Match(b) {
			http.Error(w, "bad event name", http.StatusBadRequest)
			return
		}
		if h := s.holder(r); h != nil {
			if !s.extraRate.allow("extra:" + s.rateKey(r)) {
				http.Error(w, "too many events", http.StatusTooManyRequests)
				return
			}
			s.record(r, h, "extra", x.ID+": "+string(b))
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
