package web

import (
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bpfel/passcard/internal/share"
	"github.com/bpfel/passcard/internal/store"
)

func (s *Server) passRoutes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /owner/passes", authed(s.ownerPasses))
	mux.Handle("GET /owner/passes/new", authed(s.ownerPassNew))
	mux.Handle("POST /owner/passes", authed(s.ownerPassCreate))
	mux.Handle("GET /owner/passes/{id}", authed(s.ownerPass))
	mux.Handle("POST /owner/passes/{id}", authed(s.ownerPassUpdate))
	mux.Handle("POST /owner/passes/{id}/revoke", authed(s.ownerPassRevoke))
	mux.Handle("GET /owner/share/pool", authed(s.ownerPool))
	mux.Handle("POST /owner/share/pool/replace", authed(s.ownerPoolReplace))
}

func (s *Server) passURL(p *store.Pass) string { return s.cfg.Origin() + "/p/" + p.Token }

var kindNames = map[string]string{
	store.KindManual:      "Manual",
	store.KindInPerson:    "In person",
	store.KindApplication: "Application",
	store.KindRequest:     "Access Request",
	store.KindPool:        "Pool (not handed out)",
}

type passRow struct {
	ID                                     int64
	Label, Kind, Status, Created, LastUsed string
	Devices                                int
}

func (s *Server) row(p *store.Pass) passRow {
	r := passRow{ID: p.ID, Label: p.DisplayLabel(), Kind: kindNames[p.Kind], Status: p.Status(s.store.Now()),
		Created: p.CreatedAt.Format("2 Jan 2006"), Devices: p.Devices}
	if !p.LastUsedAt.IsZero() && !p.FirstUsedAt.IsZero() {
		r.LastUsed = ago(s.store.Now(), p.LastUsedAt)
	}
	return r
}

func (s *Server) ownerPasses(w http.ResponseWriter, r *http.Request) {
	passes, err := s.store.Passes(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var rows []passRow
	for _, p := range passes {
		rows = append(rows, s.row(p))
	}
	s.renderOwner(w, r, http.StatusOK, "owner_passes", "Passes", rows)
}

func (s *Server) ownerPassNew(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if _, ok := kindNames[kind]; !ok || kind == store.KindPool || kind == store.KindRequest {
		kind = store.KindManual
	}
	expires := "never"
	if kind == store.KindInPerson {
		expires = "30d"
	}
	s.renderOwner(w, r, http.StatusOK, "owner_pass_new", "New Pass", map[string]string{"Kind": kind, "Expires": expires})
}

// parseExpiry reads the expiry choice of the Pass forms.
func (s *Server) parseExpiry(r *http.Request) (time.Time, error) {
	now := s.store.Now()
	switch v := r.PostFormValue("expires"); v {
	case "", "never":
		return time.Time{}, nil
	case "30d":
		return now.Add(30 * 24 * time.Hour), nil
	case "90d":
		return now.Add(90 * 24 * time.Hour), nil
	case "1y":
		return now.AddDate(1, 0, 0), nil
	case "keep":
		return time.Time{}, errKeep
	default:
		t, err := time.ParseInLocation("2006-01-02", v, time.Local)
		if err != nil {
			return time.Time{}, errors.New("expiry: pick a date")
		}
		return t.Add(24*time.Hour - time.Second), nil
	}
}

var errKeep = errors.New("keep")

func (s *Server) ownerPassCreate(w http.ResponseWriter, r *http.Request) {
	label := strings.TrimSpace(r.PostFormValue("label"))
	kind := r.PostFormValue("kind")
	if _, ok := kindNames[kind]; !ok || kind == store.KindPool || kind == store.KindRequest {
		kind = store.KindManual
	}
	again := map[string]string{"Kind": kind, "Label": label, "Company": r.PostFormValue("company"), "Note": r.PostFormValue("note"), "Expires": r.PostFormValue("expires")}
	if label == "" {
		s.renderOwner(w, r, http.StatusBadRequest, "owner_pass_new", "New Pass", again, "Give the Pass a label, so you know whose it is.")
		return
	}
	exp, err := s.parseExpiry(r)
	if err != nil {
		s.renderOwner(w, r, http.StatusBadRequest, "owner_pass_new", "New Pass", again, err.Error())
		return
	}
	p, err := s.store.NewPass(r.Context(), label, r.PostFormValue("company"), kind, r.PostFormValue("note"), exp)
	if err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/owner/passes/"+strconv.FormatInt(p.ID, 10), http.StatusSeeOther)
}

func (s *Server) passFromPath(w http.ResponseWriter, r *http.Request) *store.Pass {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	p, err := s.store.Pass(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil
	}
	if err != nil {
		s.fail(w, err)
		return nil
	}
	return p
}

type passPage struct {
	Pass      passRow
	Note      string
	Raw       *store.Pass
	URL       string
	QR        template.HTML
	Expires   string
	ExpiryISO string
	Devices   []deviceRow
	Events    []eventRow
	Active    bool
	Pooled    bool
	Agreed    []agreedRow
}

type agreedRow struct {
	When, Agent, Place, Lang, Label, Wording, Keep string
}

type deviceRow struct {
	N                         int
	Agent, Place, First, Last string
}

type eventRow struct {
	When, What, Place string
	Device            int
}

func (s *Server) ownerPass(w http.ResponseWriter, r *http.Request) {
	p := s.passFromPath(w, r)
	if p == nil {
		return
	}
	page, err := s.passPage(r, p)
	if err != nil {
		s.fail(w, err)
		return
	}
	if r.URL.Query().Get("mail") == "failed" {
		s.renderOwner(w, r, http.StatusOK, "owner_pass", p.DisplayLabel(), page, "Approved, but the email with the Pass could not be sent. Share the link below yourself.")
		return
	}
	if p.Kind == store.KindRequest && r.URL.Query().Get("mail") == "sent" {
		s.renderOwner(w, r, http.StatusOK, "owner_pass", p.DisplayLabel(), page, "", "Approved. The Pass was emailed.")
		return
	}
	s.renderOwner(w, r, http.StatusOK, "owner_pass", p.DisplayLabel(), page)
}

func (s *Server) passPage(r *http.Request, p *store.Pass) (*passPage, error) {
	qr, err := share.QRSVG(s.passURL(p))
	if err != nil {
		return nil, err
	}
	page := &passPage{Pass: s.row(p), Note: p.Note, Raw: p, URL: s.passURL(p), QR: template.HTML(qr),
		Active: p.Valid(s.store.Now()), Pooled: p.Kind == store.KindPool}
	if !p.ExpiresAt.IsZero() {
		page.Expires = p.ExpiresAt.Format("2 Jan 2006")
		page.ExpiryISO = p.ExpiresAt.Format("2006-01-02")
	}
	devices, err := s.store.PassDevices(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	num := map[int64]int{}
	for i, d := range devices {
		num[d.ID] = i + 1
		page.Devices = append(page.Devices, deviceRow{N: i + 1, Agent: describeAgent(d.UserAgent), Place: d.Place,
			First: d.FirstSeen.Format("2 Jan 2006 15:04"), Last: ago(s.store.Now(), d.LastSeen)})
	}
	agreed, err := s.store.PassAgreements(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range agreed {
		page.Agreed = append(page.Agreed, agreedRow{When: a.At.Format("2 Jan 2006 15:04"), Agent: describeAgent(a.UserAgent), Place: a.Place,
			Lang: a.Lang, Label: a.Label, Wording: a.Wording, Keep: a.KeepUntil.Format("2 Jan 2006")})
	}
	events, err := s.store.PassEvents(r.Context(), p.ID, 200)
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		page.Events = append(page.Events, eventRow{When: e.At.Format("2 Jan 15:04"), What: describeEvent(e), Place: e.Place, Device: num[e.DeviceID]})
	}
	return page, nil
}

func (s *Server) ownerPassUpdate(w http.ResponseWriter, r *http.Request) {
	p := s.passFromPath(w, r)
	if p == nil {
		return
	}
	exp, err := s.parseExpiry(r)
	if errors.Is(err, errKeep) {
		exp, err = p.ExpiresAt, nil
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The short forms that only label a Pass leave the rest as it is.
	keep := func(field, old string) string {
		if v, ok := r.PostForm[field]; ok && len(v) > 0 {
			return v[0]
		}
		return old
	}
	if err := s.store.UpdatePass(r.Context(), p.ID, r.PostFormValue("label"), keep("company", p.Company), keep("note", p.Note), exp); err != nil {
		s.fail(w, err)
		return
	}
	back := "/owner/passes/" + strconv.FormatInt(p.ID, 10)
	if next := r.PostFormValue("next"); strings.HasPrefix(next, "/owner/") && !strings.HasPrefix(next, "//") {
		back = next
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) ownerPassRevoke(w http.ResponseWriter, r *http.Request) {
	p := s.passFromPath(w, r)
	if p == nil {
		return
	}
	if err := s.store.RevokePass(r.Context(), p.ID); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/owner/passes/"+strconv.FormatInt(p.ID, 10), http.StatusSeeOther)
}

type poolEntry struct {
	ID  int64
	N   int
	QR  template.HTML
	URL string
}

func (s *Server) ownerPool(w http.ResponseWriter, r *http.Request) {
	pool, err := s.store.FillPool(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var entries []poolEntry
	for i, p := range pool {
		qr, err := share.QRSVG(s.passURL(p))
		if err != nil {
			s.fail(w, err)
			return
		}
		entries = append(entries, poolEntry{ID: p.ID, N: i + 1, QR: template.HTML(qr), URL: s.passURL(p)})
	}
	s.renderOwner(w, r, http.StatusOK, "owner_pool", "Offline Passes", entries)
}

// ownerPoolReplace makes the saved copies on a lost device worthless.
func (s *Server) ownerPoolReplace(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokePool(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/owner/share/pool", http.StatusSeeOther)
}

// describeAgent turns a User-Agent into "Chrome on Android" and the like.
func describeAgent(ua string) string {
	os := "unknown OS"
	for _, c := range []struct{ needle, name string }{
		{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Mac OS X", "macOS"},
		{"Windows", "Windows"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, c.needle) {
			os = c.name
			break
		}
	}
	browser := "browser"
	for _, c := range []struct{ needle, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser", "Samsung Internet"}, {"Firefox/", "Firefox"},
		{"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, c.needle) {
			browser = c.name
			break
		}
	}
	if strings.Contains(strings.ToLower(ua), "bot") || strings.Contains(ua, "Slackbot") || strings.Contains(ua, "LinkedInBot") {
		return "Link preview bot (" + truncateStr(ua, 40) + ")"
	}
	return browser + " on " + os
}

func describeEvent(e store.Event) string {
	switch e.Kind {
	case "open":
		return "Opened the Pass link"
	case "view":
		if strings.HasSuffix(e.Path, "/cv") {
			return "Read the CV"
		}
		return "Viewed the card"
	case "download":
		if e.Detail == "contact.vcf" {
			return "Saved the contact"
		}
		return "Downloaded the CV PDF"
	case "extra":
		return e.Detail
	}
	if e.Detail != "" {
		return e.Kind + ": " + e.Detail
	}
	return e.Kind
}

func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h ago"
	case d < 14*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + " days ago"
	}
	return t.Format("2 Jan 2006")
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
