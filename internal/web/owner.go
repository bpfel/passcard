package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/bpfel/passcard/internal/store"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Owner pages run a little JavaScript (passkeys, offline support, push), so
// their CSP allows same-origin scripts. Public pages keep the stricter one.
const ownerCSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; worker-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

const (
	ownerCookie    = "owner"
	ceremonyCookie = "ceremony"
	enrollCookie   = "enroll"
)

// ownerUser adapts the single Owner to the WebAuthn library.
type ownerUser struct {
	id    []byte
	name  string
	creds []webauthn.Credential
}

func (u *ownerUser) WebAuthnID() []byte                         { return u.id }
func (u *ownerUser) WebAuthnName() string                       { return "owner" }
func (u *ownerUser) WebAuthnDisplayName() string                { return u.name }
func (u *ownerUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (s *Server) initWebAuthn() error {
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          s.cfg.BaseURL.Hostname(),
		RPDisplayName: s.profile.Owner.Name,
		RPOrigins:     []string{s.cfg.Origin()},
	})
	s.wa = wa
	return err
}

func (s *Server) owner(ctx context.Context) (*ownerUser, error) {
	id, err := s.store.Setting(ctx, "owner_user_id")
	if err != nil {
		return nil, err
	}
	if id == nil {
		id = []byte(store.Token(32))
		if err := s.store.SetSetting(ctx, "owner_user_id", id); err != nil {
			return nil, err
		}
	}
	creds, err := s.store.OwnerCredentials(ctx)
	if err != nil {
		return nil, err
	}
	u := &ownerUser{id: id, name: s.profile.Owner.Name}
	for _, c := range creds {
		u.creds = append(u.creds, c.Credential)
	}
	return u, nil
}

func (s *Server) ownerRoutes(mux *http.ServeMux) {
	page := func(h http.HandlerFunc) http.Handler { return ownerHeaders(h) }
	authed := func(h http.HandlerFunc) http.Handler { return ownerHeaders(s.requireOwner(h)) }

	mux.Handle("GET /owner/{$}", page(s.ownerHome))
	mux.Handle("GET /owner/login", page(s.ownerLogin))
	mux.Handle("GET /owner/setup", page(s.ownerSetup))
	mux.Handle("POST /owner/setup", page(s.ownerSetupPost))
	mux.Handle("GET /owner/recover", page(s.ownerRecover))
	mux.Handle("POST /owner/recover", page(s.ownerRecoverPost))
	mux.Handle("POST /owner/logout", page(s.ownerLogout))
	mux.Handle("GET /owner/codes", authed(s.ownerCodes))
	mux.Handle("GET /owner/passkeys", authed(s.ownerPasskeys))
	mux.Handle("POST /owner/passkeys/delete", authed(s.ownerPasskeyDelete))
	mux.Handle("POST /owner/passkeys/codes", authed(s.ownerNewCodes))

	mux.Handle("POST /owner/api/login/begin", page(s.apiLoginBegin))
	mux.Handle("POST /owner/api/login/finish", page(s.apiLoginFinish))
	mux.Handle("POST /owner/api/register/begin", page(s.apiRegisterBegin))
	mux.Handle("POST /owner/api/register/finish", page(s.apiRegisterFinish))

	mux.Handle("GET /owner/manifest.webmanifest", page(s.ownerManifest))
	mux.Handle("GET /owner/sw.js", page(s.ownerServiceWorker))
	mux.Handle("GET /owner/icon-192.png", page(s.ownerIcon(192)))
	mux.Handle("GET /owner/icon-512.png", page(s.ownerIcon(512)))

	s.shareRoutes(mux, authed)
	s.inboxRoutes(mux, authed)
}

func ownerHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", ownerCSP)
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isOwner(r *http.Request) bool {
	ok, err := s.store.ValidOwnerSession(r.Context(), s.cookie(r, ownerCookie))
	if err != nil {
		s.log.Error("owner session", "err", err)
	}
	return ok
}

func (s *Server) requireOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isOwner(r) {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/owner/login", http.StatusSeeOther)
				return
			}
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet && !s.sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// ownerData is what owner templates receive.
type ownerData struct {
	Name     string
	Title    string
	Error    string
	Notice   string
	Body     any
	SignedIn bool
}

func (s *Server) renderOwner(w http.ResponseWriter, r *http.Request, status int, page, title string, body any, msg ...string) {
	d := ownerData{Name: s.profile.Owner.Name, Title: title, Body: body, SignedIn: s.isOwner(r)}
	if len(msg) > 0 {
		d.Error = msg[0]
	}
	if len(msg) > 1 {
		d.Notice = msg[1]
	}
	var buf bytes.Buffer
	if err := s.pages[page].Execute(&buf, d); err != nil {
		s.log.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) ownerHome(w http.ResponseWriter, r *http.Request) {
	if !s.isOwner(r) {
		has, err := s.store.HasOwner(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		if !has {
			http.Redirect(w, r, "/owner/setup", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/owner/login", http.StatusSeeOther)
		return
	}
	s.renderOwner(w, r, http.StatusOK, "owner_home", "Home", s.homeStats(r.Context()))
}

func (s *Server) ownerLogin(w http.ResponseWriter, r *http.Request) {
	s.renderOwner(w, r, http.StatusOK, "owner_login", "Sign in", nil)
}

func (s *Server) ownerSetup(w http.ResponseWriter, r *http.Request) {
	if has, _ := s.store.HasOwner(r.Context()); has {
		http.Redirect(w, r, "/owner/login", http.StatusSeeOther)
		return
	}
	s.renderOwner(w, r, http.StatusOK, "owner_setup", "Set up", map[string]bool{"Enrolled": s.enrolled(r)})
}

func (s *Server) ownerSetupPost(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) || !s.authRate.allow("setup:"+rateKey(r)) {
		http.Error(w, "too many attempts, wait a minute", http.StatusTooManyRequests)
		return
	}
	ok, err := s.store.CheckSetupCode(r.Context(), r.PostFormValue("code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		s.renderOwner(w, r, http.StatusForbidden, "owner_setup", "Set up", map[string]bool{}, "That setup code is not right.")
		return
	}
	s.grantEnroll(w)
	http.Redirect(w, r, "/owner/setup", http.StatusSeeOther)
}

func (s *Server) ownerRecover(w http.ResponseWriter, r *http.Request) {
	s.renderOwner(w, r, http.StatusOK, "owner_recover", "Recover", map[string]bool{"Enrolled": s.enrolled(r)})
}

func (s *Server) ownerRecoverPost(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) || !s.authRate.allow("recover:"+rateKey(r)) {
		http.Error(w, "too many attempts, wait a minute", http.StatusTooManyRequests)
		return
	}
	ok, err := s.store.UseRecoveryCode(r.Context(), r.PostFormValue("code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		s.renderOwner(w, r, http.StatusForbidden, "owner_recover", "Recover", map[string]bool{}, "That recovery code is not valid or was already used.")
		return
	}
	// Whoever lost a device might have lost it to someone: sign everything out.
	if err := s.store.EndAllOwnerSessions(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	s.grantEnroll(w)
	http.Redirect(w, r, "/owner/recover", http.StatusSeeOther)
}

func (s *Server) grantEnroll(w http.ResponseWriter) {
	tok := store.Token(32)
	s.enroll.put(tok, true)
	s.setCookie(w, enrollCookie, tok, 10*time.Minute, http.SameSiteStrictMode)
}

func (s *Server) enrolled(r *http.Request) bool {
	_, ok := s.enroll.peek(s.cookie(r, enrollCookie))
	return ok
}

func (s *Server) ownerLogout(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if tok := s.cookie(r, ownerCookie); tok != "" {
		_ = s.store.EndOwnerSession(r.Context(), tok)
	}
	s.clearCookie(w, ownerCookie)
	http.Redirect(w, r, "/owner/login", http.StatusSeeOther)
}

func (s *Server) ownerCodes(w http.ResponseWriter, r *http.Request) {
	codes, ok := s.shownOne.take(s.cookie(r, ownerCookie))
	if !ok {
		http.Redirect(w, r, "/owner/passkeys", http.StatusSeeOther)
		return
	}
	s.renderOwner(w, r, http.StatusOK, "owner_codes", "Recovery codes", codes)
}

type passkeyRow struct {
	ID, Name, Created, LastUsed string
}

func (s *Server) ownerPasskeys(w http.ResponseWriter, r *http.Request) {
	creds, err := s.store.OwnerCredentials(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var rows []passkeyRow
	for _, c := range creds {
		row := passkeyRow{ID: base64.RawURLEncoding.EncodeToString(c.Credential.ID), Name: c.Name, Created: c.CreatedAt.Format("2 Jan 2006")}
		if !c.LastUsedAt.IsZero() {
			row.LastUsed = c.LastUsedAt.Format("2 Jan 2006 15:04")
		}
		rows = append(rows, row)
	}
	notice := ""
	if r.URL.Query().Get("removed") == "1" {
		notice = "Passkey removed. Devices that signed in with it are signed out."
	}
	s.renderOwner(w, r, http.StatusOK, "owner_passkeys", "Passkeys", rows, "", notice)
}

func (s *Server) ownerPasskeyDelete(w http.ResponseWriter, r *http.Request) {
	id, err := base64.RawURLEncoding.DecodeString(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := s.store.DeleteOwnerCredential(r.Context(), id); err != nil {
		s.renderOwner(w, r, http.StatusConflict, "owner_passkeys", "Passkeys", nil, err.Error())
		return
	}
	http.Redirect(w, r, "/owner/passkeys?removed=1", http.StatusSeeOther)
}

func (s *Server) ownerNewCodes(w http.ResponseWriter, r *http.Request) {
	codes, err := s.store.NewRecoveryCodes(r.Context(), 10)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.shownOne.put(s.cookie(r, ownerCookie), codes)
	http.Redirect(w, r, "/owner/codes", http.StatusSeeOther)
}

// --- WebAuthn API ---

func (s *Server) apiGuard(w http.ResponseWriter, r *http.Request) bool {
	if !s.sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request refused"})
		return false
	}
	if !s.authRate.allow("webauthn:" + rateKey(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts, wait a minute"})
		return false
	}
	return true
}

func (s *Server) startCeremony(w http.ResponseWriter, sd *webauthn.SessionData) {
	tok := store.Token(32)
	s.ceremony.put(tok, sd)
	s.setCookie(w, ceremonyCookie, tok, 5*time.Minute, http.SameSiteStrictMode)
}

func (s *Server) endCeremony(w http.ResponseWriter, r *http.Request) (*webauthn.SessionData, bool) {
	sd, ok := s.ceremony.take(s.cookie(r, ceremonyCookie))
	s.clearCookie(w, ceremonyCookie)
	return sd, ok
}

func (s *Server) apiLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.apiGuard(w, r) {
		return
	}
	u, err := s.owner(r.Context())
	if err != nil {
		s.failJSON(w, err)
		return
	}
	if len(u.creds) == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no passkey registered yet: use the setup code first"})
		return
	}
	opts, sd, err := s.wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.failJSON(w, err)
		return
	}
	s.startCeremony(w, sd)
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) apiLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.apiGuard(w, r) {
		return
	}
	sd, ok := s.endCeremony(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sign-in timed out, try again"})
		return
	}
	u, err := s.owner(r.Context())
	if err != nil {
		s.failJSON(w, err)
		return
	}
	cred, err := s.wa.FinishLogin(u, *sd, r)
	if err != nil {
		s.log.Warn("passkey sign-in failed", "ip", clientIP(r), "err", err)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that passkey was not accepted"})
		return
	}
	if err := s.store.UpdateOwnerCredential(r.Context(), cred); err != nil {
		s.failJSON(w, err)
		return
	}
	if _, err := s.signIn(w, r, cred.ID); err != nil {
		s.failJSON(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"next": "/owner/"})
}

// Registering needs a signed-in Owner (adding a passkey) or a one-time
// enrolment grant from the setup code or a recovery code.
func (s *Server) mayRegister(r *http.Request) bool {
	return s.isOwner(r) || s.enrolled(r)
}

func (s *Server) apiRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.apiGuard(w, r) {
		return
	}
	if !s.mayRegister(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not allowed to add a passkey"})
		return
	}
	u, err := s.owner(r.Context())
	if err != nil {
		s.failJSON(w, err)
		return
	}
	var exclude []protocol.CredentialDescriptor
	for _, c := range u.creds {
		exclude = append(exclude, c.Descriptor())
	}
	opts, sd, err := s.wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
	)
	if err != nil {
		s.failJSON(w, err)
		return
	}
	s.startCeremony(w, sd)
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) apiRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !s.apiGuard(w, r) {
		return
	}
	wasOwner := s.isOwner(r)
	if !wasOwner && !s.enrolled(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not allowed to add a passkey"})
		return
	}
	sd, ok := s.endCeremony(w, r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "registration timed out, try again"})
		return
	}
	u, err := s.owner(r.Context())
	if err != nil {
		s.failJSON(w, err)
		return
	}
	cred, err := s.wa.FinishRegistration(u, *sd, r)
	if err != nil {
		s.log.Warn("passkey registration failed", "err", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the passkey could not be registered"})
		return
	}
	first := len(u.creds) == 0
	name := deviceName(r.UserAgent())
	if err := s.store.AddOwnerCredential(r.Context(), name, cred); err != nil {
		s.failJSON(w, err)
		return
	}
	session := s.cookie(r, ownerCookie)
	if !wasOwner {
		s.enroll.take(s.cookie(r, enrollCookie)) // grants are single-use
		s.clearCookie(w, enrollCookie)
		if session, err = s.signIn(w, r, cred.ID); err != nil {
			s.failJSON(w, err)
			return
		}
	}
	next := "/owner/passkeys"
	if first || !wasOwner {
		// First passkey, or a recovery: issue a fresh set of recovery codes.
		codes, err := s.store.NewRecoveryCodes(r.Context(), 10)
		if err != nil {
			s.failJSON(w, err)
			return
		}
		s.shownOne.put(session, codes)
		next = "/owner/codes"
	}
	writeJSON(w, http.StatusOK, map[string]string{"next": next})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, credentialID []byte) (string, error) {
	tok, err := s.store.NewOwnerSession(r.Context(), credentialID, r.UserAgent())
	if err != nil {
		return "", err
	}
	s.setCookie(w, ownerCookie, tok, store.OwnerSessionTTL, http.SameSiteStrictMode)
	return tok, nil
}

// deviceName gives a passkey a recognisable default name.
func deviceName(ua string) string {
	switch {
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		return "iPhone/iPad"
	case strings.Contains(ua, "Mac OS"):
		return "Mac"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	}
	return "Device"
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.log.Error("owner", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (s *Server) failJSON(w http.ResponseWriter, err error) {
	s.log.Error("owner api", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

// ownerIcon serves the PWA icons, rendered from the pixel avatar.
func (s *Server) ownerIcon(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g := s.profile.AvatarGrid
		if g == nil {
			http.NotFound(w, r)
			return
		}
		bg, _ := g.At(0, 0) // the avatar's own background, so maskable crops look right
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(g.PNG(size, bg))
	}
}

func (s *Server) ownerManifest(w http.ResponseWriter, r *http.Request) {
	icons := []map[string]string{}
	if s.profile.AvatarGrid != nil {
		for _, sz := range []string{"192", "512"} {
			icons = append(icons, map[string]string{"src": "/owner/icon-" + sz + ".png", "sizes": sz + "x" + sz, "type": "image/png", "purpose": "any maskable"})
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "application/manifest+json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":             s.profile.Owner.Name + " · Owner",
		"short_name":       firstNonEmpty(s.profile.Owner.Nickname, "Owner"),
		"start_url":        "/owner/",
		"scope":            "/owner/",
		"display":          "standalone",
		"background_color": "#121212",
		"theme_color":      "#c71c49",
		"icons":            icons,
	})
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
