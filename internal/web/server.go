// Package web serves the site over HTTP.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/public"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server renders the site from one loaded Profile.
type Server struct {
	profile *content.Profile
	pages   map[string]*template.Template
	log     *slog.Logger
	started time.Time
	css     string // stylesheet URL, versioned by content hash so deploys bust caches
}

// New prepares the templates and returns a Server for p.
func New(p *content.Profile, log *slog.Logger) (*Server, error) {
	s := &Server{profile: p, pages: map[string]*template.Template{}, log: log, started: time.Now()}
	css, err := staticFS.ReadFile("static/style.css")
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(css)
	s.css = "/static/style.css?v=" + hex.EncodeToString(sum[:6])
	for _, page := range []string{"card", "cv", "notfound"} {
		t, err := template.New("layout.html").ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", page, err)
		}
		s.pages[page] = t
	}
	return s, nil
}

// Handler returns the site's routes wrapped in the security headers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", cacheFor(24*time.Hour, http.StripPrefix("/static/", http.FileServerFS(static))))
	mux.HandleFunc("GET /avatar.svg", s.avatar)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
	})
	mux.HandleFunc("GET /{$}", s.root)
	for _, lang := range s.profile.Languages {
		mux.HandleFunc("GET /"+lang+"/{$}", s.card(lang))
		mux.HandleFunc("GET /"+lang+"/cv", s.cv(lang))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.notFound(w, r, s.profile.Languages[0])
	})
	return securityHeaders(mux)
}

// root sends the visitor to their preferred language.
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	lang := negotiate(r.Header.Get("Accept-Language"), s.profile.Languages)
	w.Header().Set("Vary", "Accept-Language")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/"+lang+"/", http.StatusFound)
}

func (s *Server) card(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "card", lang, "", public.NewCard(s.profile, lang))
	}
}

func (s *Server) cv(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "cv", lang, "/cv", public.NewCV(s.profile, lang))
	}
}

func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	if len(s.profile.AvatarSVG) == 0 {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	// An SVG opened directly is a document: keep it inert.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "public, max-age=3600")
	http.ServeContent(w, r, "avatar.svg", s.started, bytes.NewReader(s.profile.AvatarSVG))
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, lang string) {
	s.render(w, r, http.StatusNotFound, "notfound", lang, "", nil)
}

// pageData is what every template receives.
type pageData struct {
	Lang      string
	CSS       string
	T         map[string]string
	Name      string
	HasAvatar bool
	Page      string
	LangLinks []langLink
	Body      any
}

type langLink struct {
	Lang    string
	Href    string
	Current bool
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page, lang, suffix string, body any) {
	data := pageData{
		Lang:      lang,
		CSS:       s.css,
		T:         ui[lang],
		Name:      s.profile.Owner.Name,
		HasAvatar: len(s.profile.AvatarSVG) > 0,
		Page:      page,
		Body:      body,
	}
	if len(s.profile.Languages) > 1 {
		for _, l := range s.profile.Languages {
			data.LangLinks = append(data.LangLinks, langLink{Lang: l, Href: "/" + l + "/" + strings.TrimPrefix(suffix, "/"), Current: l == lang})
		}
	}
	var buf bytes.Buffer
	if err := s.pages[page].Execute(&buf, data); err != nil {
		s.log.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Language", lang)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(buf.Bytes())
	}
}

func cacheFor(d time.Duration, next http.Handler) http.Handler {
	v := "public, max-age=" + strconv.Itoa(int(d.Seconds()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", v)
		next.ServeHTTP(w, r)
	})
}
