// Package web serves the site over HTTP.
package web

import (
	"bytes"
	"context"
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
	"sync"
	"time"

	"github.com/bpfel/passcard/internal/config"
	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/geo"
	"github.com/bpfel/passcard/internal/mail"
	"github.com/bpfel/passcard/internal/notify"
	"github.com/bpfel/passcard/internal/pow"
	"github.com/bpfel/passcard/internal/store"
	"github.com/go-webauthn/webauthn/webauthn"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Deps are what a Server needs.
type Deps struct {
	Profile *content.Profile
	Config  *config.Config
	Store   *store.Store
	Log     *slog.Logger
	Mail    mail.Sender // nil: chosen from Config
}

// Server renders the site from one loaded Profile.
type Server struct {
	profile *content.Profile
	cfg     *config.Config
	store   *store.Store
	log     *slog.Logger
	pages   map[string]*template.Template
	started time.Time
	assets  map[string]string // file name → URL versioned by content hash, so deploys bust caches

	wa           *webauthn.WebAuthn
	ceremony     *ttlMap[*webauthn.SessionData] // WebAuthn ceremonies in flight
	enroll       *ttlMap[bool]                  // one-time grants to register a passkey
	untrustedXFF sync.Once                      // logs the first forwarded address that is not trusted
	shownOne     *ttlMap[[]string]              // recovery codes waiting to be shown once
	authRate     *limiter
	passRate     *limiter
	formRate     *limiter
	mailRate     *limiter // confirmation mails, all visitors together
	askRate      *limiter // access requests per visitor
	writeRate    *limiter // contact messages per visitor
	extraRate    *limiter
	extraMux     *http.ServeMux // the Owner's own pages
	mail         mail.Sender
	pow          *pow.Checker
	push         *notify.Notifier
	notify       notifier // nil means no notifications
	geo          *geo.DB  // nil: no places in Pass logs
}

// notifier tells the Owner about events (push, mail).
type notifier interface {
	PassOpened(ctx context.Context, v *store.Visit, where string)
	PassReturned(ctx context.Context, p *store.Pass)
	RequestVerified(ctx context.Context, r *store.Request)
	MessageReceived(ctx context.Context, m *store.Message)
	OwnerSignedIn(ctx context.Context, where string)
	PasskeyAdded(ctx context.Context, where string)
	RecoveryUsed(ctx context.Context, where string)
}

// public and owner page templates, each parsed with its layout.
var (
	publicPages = []string{"card", "notfound", "pass_invalid", "terms", "request", "request_sent", "request_confirm", "request_done", "request_expired", "contact", "contact_sent", "privacy"}
	fullPages   = map[string]string{"card_full": "card", "cv_full": "cv"}
	ownerPages  = []string{"owner_login", "owner_setup", "owner_recover", "owner_home", "owner_codes", "owner_passkeys", "owner_share", "owner_contact", "owner_link", "owner_passes", "owner_pass", "owner_pass_new", "owner_pool", "owner_inbox", "owner_request", "owner_stats"}
)

// powMax bounds the proof-of-work search: about a second in a phone browser.
const powMax = 60000

// Background runs the hourly jobs: reminders, retention and the daily backup. It returns when
// ctx is done.
func (s *Server) Background(ctx context.Context) {
	run := func() {
		s.push.Remind(ctx)
		for _, l := range []*limiter{s.authRate, s.passRate, s.formRate, s.askRate, s.writeRate, s.extraRate} {
			l.sweep()
		}
		if n, err := s.store.Cleanup(ctx); err != nil {
			s.log.Error("cleanup", "err", err)
		} else if n > 0 {
			s.log.Info("retention cleanup", "deleted", n)
		}
		// After the cleanup, so that a copy never holds more than it has to.
		if path, err := s.store.Backup(ctx, s.cfg.DataDir); err != nil {
			s.log.Error("backup", "err", err)
		} else if path != "" {
			s.log.Info("backup written", "file", path)
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

// New prepares the templates and returns a Server.
func New(d Deps) (*Server, error) {
	s := &Server{
		profile:   d.Profile,
		cfg:       d.Config,
		store:     d.Store,
		log:       d.Log,
		pages:     map[string]*template.Template{},
		started:   time.Now(),
		assets:    map[string]string{},
		ceremony:  newTTLMap[*webauthn.SessionData](5 * time.Minute),
		enroll:    newTTLMap[bool](10 * time.Minute),
		shownOne:  newTTLMap[[]string](10 * time.Minute),
		authRate:  newLimiter(10, 10),
		passRate:  newLimiter(30, 30),
		formRate:  newLimiter(5, 10),
		mailRate:  newLimiter(1, 30),
		askRate:   newLimiter(5.0/60, 5),
		writeRate: newLimiter(10.0/(24*60), 10),
		extraRate: newLimiter(30, 60),
		extraMux:  http.NewServeMux(),
		mail:      d.Mail,
	}
	if s.mail == nil {
		s.mail = mail.New(d.Config, d.Log)
	}
	ctx := context.Background()
	key, err := d.Store.Setting(ctx, "pow_key")
	if err != nil {
		return nil, err
	}
	if key == nil {
		key = []byte(store.Token(32))
		if err := d.Store.SetSetting(ctx, "pow_key", key); err != nil {
			return nil, err
		}
	}
	s.pow = pow.New(key, powMax)
	if s.push, err = notify.New(ctx, d.Store, d.Config, s.mail, d.Log); err != nil {
		return nil, err
	}
	s.notify = s.push
	if s.geo, err = geo.Open(d.Config.GeoIPDB); err != nil {
		return nil, fmt.Errorf("geoip database: %w", err)
	}
	entries, err := fs.ReadDir(staticFS, "static")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		b, err := staticFS.ReadFile("static/" + e.Name())
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		s.assets[e.Name()] = "/static/" + e.Name() + "?v=" + hex.EncodeToString(sum[:6])
	}
	funcs := template.FuncMap{"asset": s.asset, "flag": flag}
	for _, page := range publicPages {
		if err := s.parse(page, "layout.html", funcs); err != nil {
			return nil, err
		}
	}
	for name, page := range fullPages {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS,
			"templates/layout.html", "templates/"+page+".html", "templates/full_parts.html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	for _, page := range ownerPages {
		if err := s.parse(page, "owner_layout.html", funcs); err != nil {
			return nil, err
		}
	}
	if err := s.extraRoutes(s.extraMux); err != nil {
		return nil, fmt.Errorf("extras: %w", err)
	}
	if err := s.initWebAuthn(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Server) parse(page, layout string, funcs template.FuncMap) error {
	files := []string{"templates/" + layout, "templates/" + page + ".html"}
	if layout == "layout.html" {
		files = append(files, "templates/form_parts.html")
	}
	t, err := template.New(layout).Funcs(funcs).ParseFS(templateFS, files...)
	if err != nil {
		return fmt.Errorf("parse template %s: %w", page, err)
	}
	s.pages[page] = t
	return nil
}

func (s *Server) asset(name string) string {
	if u, ok := s.assets[name]; ok {
		return u
	}
	return "/static/" + name
}

// Handler returns the site's routes wrapped in the security headers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", cacheFor(24*time.Hour, http.StripPrefix("/static/", http.FileServerFS(static))))
	mux.HandleFunc("GET /photo", s.photo(s.profile.Owner.Photo, func() []byte { return s.profile.PhotoBytes }))
	mux.HandleFunc("GET /photo/phone", s.photo(s.profile.Owner.PhotoPhone, func() []byte { return s.profile.PhotoPhoneBytes }))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("User-agent: *\nAllow: /\nDisallow: /owner/\n"))
	})
	mux.HandleFunc("GET /{$}", s.root)
	for _, lang := range s.profile.Languages {
		mux.HandleFunc("GET /"+lang+"/{$}", s.card(lang))
		mux.HandleFunc("GET /"+lang+"/cv", s.cv(lang))
		mux.HandleFunc("GET /"+lang+"/terms", s.readTerms(lang))
		mux.HandleFunc("GET /"+lang+"/cv.pdf", s.cvPDF(lang))
		mux.HandleFunc("GET /"+lang+"/contact.vcf", s.contactVCF(lang))
		mux.Handle("/"+lang+"/x/", s.extraMux)
	}
	mux.HandleFunc("GET /p/{token}", s.openPass)
	mux.HandleFunc("POST /p/{token}", s.openPass)
	s.requestRoutes(mux)
	s.ownerRoutes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.notFound(w, r, s.pathLang(r))
	})
	return securityHeaders(limitBody(mux))
}

// maxBody is plenty for every form and passkey answer of the site.
const maxBody = 64 << 10

// limitBody keeps anyone from filling the server's memory with a huge upload.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxBody {
			w.Header().Set("Connection", "close")
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// root sends the visitor to their preferred language.
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	lang := negotiate(r.Header.Get("Accept-Language"), s.profile.Languages)
	w.Header().Set("Vary", "Accept-Language")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/"+lang+"/", http.StatusFound)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, lang string) {
	_, suffix, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), lang+"/")
	s.renderEither(w, r, http.StatusNotFound, "notfound", lang, suffix, s.profile.NotFoundNote.In(lang))
}

// pathLang is the language an address starts with, or else the visitor's.
func (s *Server) pathLang(r *http.Request) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	for _, l := range s.profile.Languages {
		if l == first {
			return l
		}
	}
	return negotiate(r.Header.Get("Accept-Language"), s.profile.Languages)
}

// pageData is what every template receives.
type pageData struct {
	Lang      string
	T         map[string]string
	Name      string
	Page      string
	Terms     bool        // there are terms to agree to
	Holder    bool        // a Pass holder is looking
	HolderFor string      // the Pass's label, if it has one, for the banner
	Extras    []extraLink // buttons on the Card
	CVExtra   *extraLink  // the Owner's own interactive CV, on Full pages
	LangLinks []langLink
	Links     []content.Link // shown in the footer
	Body      any
}

type langLink struct {
	Lang    string
	Href    string
	Current bool
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page, lang, suffix string, body any) {
	s.renderWith(w, r, status, page, lang, suffix, body, nil)
}

// renderEither shows a page anyone may read. Pass holders keep their banner
// and links on it.
func (s *Server) renderEither(w http.ResponseWriter, r *http.Request, status int, page, lang, suffix string, body any) {
	w.Header().Set("Vary", "Cookie")
	h := s.holder(r)
	if h != nil {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	s.renderWith(w, r, status, page, lang, suffix, body, h)
}

func (s *Server) renderWith(w http.ResponseWriter, r *http.Request, status int, page, lang, suffix string, body any, h *store.Holder) {
	data := pageData{
		Holder:  h != nil,
		Terms:   s.profile.Terms != nil,
		Lang:    lang,
		T:       ui[lang],
		Name:    s.profile.Owner.Name,
		Page:    strings.TrimSuffix(page, "_full"),
		Links:   s.profile.Links,
		Extras:  s.extraLinks(lang, h != nil),
		CVExtra: s.cvExtra(lang, h != nil),
		Body:    body,
	}
	if h != nil {
		data.HolderFor = strings.TrimSpace(h.Pass.Label)
	}
	if len(s.profile.Languages) > 1 {
		for _, l := range s.profile.Languages {
			href := "/" + l + "/" + strings.TrimPrefix(suffix, "/")
			if (page == "terms" || page == "pass_invalid") && suffix == "" { // the address of a Pass has no language
				href = "?lang=" + l
			}
			data.LangLinks = append(data.LangLinks, langLink{Lang: l, Href: href, Current: l == lang})
		}
	}
	var buf bytes.Buffer
	if err := s.pages[page].Execute(&buf, data); err != nil {
		s.log.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodGet && status == http.StatusOK {
		s.countView(r, data.Page, lang, h != nil)
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Length", strconv.Itoa(buf.Len()))
	if hd.Get("Cache-Control") == "" {
		hd.Set("Cache-Control", "no-cache")
	}
	hd.Set("Content-Language", lang)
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
