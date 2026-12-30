package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bpfel/passcard/internal/full"
	mailer "github.com/bpfel/passcard/internal/mail"
	"github.com/bpfel/passcard/internal/pow"
	"github.com/bpfel/passcard/internal/store"
)

// Form pages run one same-origin script (the proof-of-work spam check).
const formCSP = "default-src 'none'; script-src 'self'; connect-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// reasons a visitor can give, in order.
var reasons = []string{"recruiting", "project", "collaboration", "met", "curious"}

func validReason(r string) bool {
	for _, v := range reasons {
		if v == r {
			return true
		}
	}
	return false
}

func formHeaders(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", formCSP)
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	}
}

func (s *Server) requestRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pow", s.powChallenge)
	for _, lang := range s.profile.Languages {
		mux.HandleFunc("GET /"+lang+"/request", formHeaders(s.requestForm(lang)))
		mux.HandleFunc("POST /"+lang+"/request", formHeaders(s.requestSubmit(lang)))
		mux.HandleFunc("GET /"+lang+"/contact", formHeaders(s.contactForm(lang)))
		mux.HandleFunc("POST /"+lang+"/contact", formHeaders(s.contactSubmit(lang)))
		mux.HandleFunc("GET /"+lang+"/privacy", s.privacy(lang))
	}
	mux.HandleFunc("GET /r/{token}", s.confirmPage)
	mux.HandleFunc("POST /r/{token}", s.confirmSubmit)
}

func (s *Server) powChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.formRate.allow("pow:" + rateKey(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow down"})
		return
	}
	writeJSON(w, http.StatusOK, s.pow.Issue())
}

// formPage is the data of the request and contact forms.
type formPage struct {
	Reasons []reasonOpt
	Values  map[string]string
	Error   string          // about the whole form
	Errors  map[string]bool // fields to correct
	Holder  bool
	Contact *full.Contact // for Pass holders
}

type reasonOpt struct {
	Key, Label string
	Selected   bool
}

func (s *Server) formPage(lang string, values map[string]string, errMsg string) formPage {
	f := formPage{Values: values, Error: errMsg}
	for _, k := range reasons {
		f.Reasons = append(f.Reasons, reasonOpt{Key: k, Label: ui[lang]["reason_"+k], Selected: values["reason"] == k})
	}
	return f
}

func (s *Server) requestForm(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f := s.formPage(lang, map[string]string{"reason": r.URL.Query().Get("reason")}, "")
		f.Holder = s.holder(r) != nil
		s.render(w, r, http.StatusOK, "request", lang, "/request", f)
	}
}

// screen runs the checks every public form shares. It returns a message for
// the visitor, or "" when the submission may go on. spam is true when the
// submission should be silently dropped (and answered as if it worked).
func (s *Server) screen(r *http.Request, lang string) (msg string, spam bool) {
	if !s.sameOrigin(r) {
		return ui[lang]["err_generic"], false
	}
	if r.PostFormValue("website") != "" { // honeypot: only bots fill it
		return "", true
	}
	if !s.formRate.allow("form:" + rateKey(r)) {
		return ui[lang]["err_rate"], false
	}
	if err := s.pow.Verify(r.PostFormValue("pow")); err != nil {
		if errors.Is(err, pow.ErrExpired) {
			return ui[lang]["err_pow_old"], false
		}
		return ui[lang]["err_pow"], false
	}
	return "", false
}

func field(r *http.Request, name string, max int) string {
	v := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(name), "\x00", ""))
	if utf8.RuneCountInString(v) > max {
		v = string([]rune(v)[:max])
	}
	return v
}

// line is field for one line of text: line breaks and runs of spaces become
// one space, so a name can't add lines to a mail.
func line(r *http.Request, name string, max int) string {
	return strings.Join(strings.Fields(field(r, name, max)), " ")
}

func anyTrue(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}

func validEmail(v string) bool {
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v && len(v) <= 200 && !strings.ContainsAny(v, " <>\r\n")
}

func (s *Server) requestSubmit(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		values := map[string]string{
			"name": line(r, "name", 100), "company": line(r, "company", 100),
			"email": strings.ToLower(field(r, "email", 200)), "reason": field(r, "reason", 20), "message": field(r, "message", 1000),
		}
		fail := func(msg string) {
			s.render(w, r, http.StatusBadRequest, "request", lang, "/request", s.formPage(lang, values, msg))
		}
		msg, spam := s.screen(r, lang)
		if spam {
			s.render(w, r, http.StatusOK, "request_sent", lang, "", nil)
			return
		}
		if msg != "" {
			fail(msg)
			return
		}
		errs := map[string]bool{"name": values["name"] == "", "email": !validEmail(values["email"]), "reason": !validReason(values["reason"])}
		if anyTrue(errs) {
			f := s.formPage(lang, values, "")
			f.Errors = errs
			s.render(w, r, http.StatusBadRequest, "request", lang, "/request", f)
			return
		}
		if !s.mail.Enabled() {
			s.log.Error("access request refused: mail is not configured")
			fail(ui[lang]["err_unavailable"])
			return
		}
		// At most 3 requests per address a day; more are dropped quietly.
		if n, err := s.store.RecentRequestsFrom(r.Context(), values["email"], s.store.Now().Add(-24*time.Hour)); err != nil || n >= 3 {
			s.render(w, r, http.StatusOK, "request_sent", lang, "", nil)
			return
		}
		// One visitor must not use up the mails for everyone.
		if !s.askRate.allow("ask:" + rateKey(r)) {
			fail(ui[lang]["err_rate"])
			return
		}
		// This mail goes to an address nobody has confirmed yet. It must not
		// carry anything the visitor typed, nor go out in bulk.
		if !s.mailRate.allow("verify") {
			s.log.Warn("access request refused: too many confirmation mails this hour")
			fail(ui[lang]["err_unavailable"])
			return
		}
		req := &store.Request{Lang: lang, Name: values["name"], Company: values["company"], Email: values["email"], Reason: values["reason"], Message: values["message"]}
		tok, err := s.store.NewRequest(r.Context(), req)
		if err != nil {
			s.fail(w, err)
			return
		}
		link := s.cfg.Origin() + "/r/" + tok
		body := fmt.Sprintf(ui[lang]["mail_verify_body"], s.profile.Owner.Name, link)
		if err := s.mail.Send(r.Context(), mailer.Message{To: req.Email, Subject: fmt.Sprintf(ui[lang]["mail_verify_subject"], s.profile.Owner.Name), Body: body, ReplyTo: s.profile.Contact.PrivacyEmail}); err != nil {
			s.log.Error("verify mail", "err", err)
			fail(ui[lang]["err_unavailable"])
			return
		}
		s.count(r, "request:sent")
		s.render(w, r, http.StatusOK, "request_sent", lang, "", nil)
	}
}

// The magic link only shows a button: mail scanners that open links must
// not confirm requests on the visitor's behalf.
// The site-wide Referrer-Policy (same-origin) keeps the token on this site;
// "no-referrer" would make browsers send Origin: null on the confirm post.
func (s *Server) confirmPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	req, err := s.store.RequestByVerifyToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		lang := negotiate(r.Header.Get("Accept-Language"), s.profile.Languages)
		s.render(w, r, http.StatusNotFound, "request_expired", lang, "", nil)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, http.StatusOK, "request_confirm", s.langOr(req.Lang), "", map[string]string{"Token": r.PathValue("token"), "Name": req.Name})
}

func (s *Server) confirmSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	req, err := s.store.VerifyRequest(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		lang := negotiate(r.Header.Get("Accept-Language"), s.profile.Languages)
		s.render(w, r, http.StatusNotFound, "request_expired", lang, "", nil)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.count(r, "request:confirmed")
	if s.notify != nil {
		s.notify.RequestVerified(r.Context(), req)
	}
	s.render(w, r, http.StatusOK, "request_done", s.langOr(req.Lang), "", nil)
}

func (s *Server) langOr(lang string) string {
	for _, l := range s.profile.Languages {
		if l == lang {
			return l
		}
	}
	return s.profile.Languages[0]
}

// renderContact shows the contact form, for Pass holders with the Owner's
// contact details beside it.
func (s *Server) renderContact(w http.ResponseWriter, r *http.Request, status int, lang string, f formPage) {
	label := ""
	if h := s.holder(r); h != nil {
		label, f.Contact = h.Pass.DisplayLabel(), full.NewContact(s.profile)
	}
	s.renderWith(w, r, status, "contact", lang, "/contact", f, label)
}

func (s *Server) contactForm(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.renderContact(w, r, http.StatusOK, lang, s.formPage(lang, map[string]string{}, ""))
	}
}

// maxMessagesPerDay keeps a flood from filling the disk and the inbox.
const maxMessagesPerDay = 100

func (s *Server) contactSubmit(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		values := map[string]string{"name": line(r, "name", 100), "email": strings.ToLower(field(r, "email", 200)), "message": field(r, "message", 2000)}
		fail := func(msg string) {
			s.renderContact(w, r, http.StatusBadRequest, lang, s.formPage(lang, values, msg))
		}
		msg, spam := s.screen(r, lang)
		if spam {
			s.render(w, r, http.StatusOK, "contact_sent", lang, "", nil)
			return
		}
		if msg != "" {
			fail(msg)
			return
		}
		errs := map[string]bool{"name": values["name"] == "", "email": !validEmail(values["email"]), "message": len(values["message"]) < 2}
		if anyTrue(errs) {
			f := s.formPage(lang, values, "")
			f.Errors = errs
			s.renderContact(w, r, http.StatusBadRequest, lang, f)
			return
		}
		if !s.writeRate.allow("write:" + rateKey(r)) {
			fail(ui[lang]["err_unavailable"])
			return
		}
		if n, err := s.store.MessagesSince(r.Context(), s.store.Now().Add(-24*time.Hour)); err != nil || n >= maxMessagesPerDay {
			s.log.Warn("message refused: too many today", "err", err)
			fail(ui[lang]["err_unavailable"])
			return
		}
		m := &store.Message{Lang: lang, Name: values["name"], Email: values["email"], Body: values["message"]}
		if err := s.store.NewMessage(r.Context(), m); err != nil {
			s.fail(w, err)
			return
		}
		s.count(r, "message")
		if s.notify != nil {
			s.notify.MessageReceived(r.Context(), m)
		}
		s.render(w, r, http.StatusOK, "contact_sent", lang, "", nil)
	}
}

type privacyPage struct {
	KeepYears         int // proof of the terms; 0: no terms
	Controller, Email string
}

func (s *Server) privacy(lang string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := privacyPage{Controller: s.profile.Owner.Name, Email: s.profile.Contact.PrivacyEmail}
		if t := s.profile.Terms; t != nil {
			p.KeepYears = t.KeepYears
		}
		s.renderEither(w, r, http.StatusOK, "privacy", lang, "/privacy", p)
	}
}
