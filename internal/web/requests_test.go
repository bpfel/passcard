package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bpfel/passcard/internal/mail"
	"github.com/bpfel/passcard/internal/pow"
	"github.com/bpfel/passcard/internal/store"
)

func solvePow(t *testing.T, s *Server) string {
	t.Helper()
	ch := s.pow.Issue()
	for n := 0; n <= ch.Max; n++ {
		sum := sha256.Sum256([]byte(ch.Salt + strconv.Itoa(n)))
		if hex.EncodeToString(sum[:]) == ch.Challenge {
			b, _ := json.Marshal(pow.Solution{Challenge: ch, Number: n})
			return base64.StdEncoding.EncodeToString(b)
		}
	}
	t.Fatal("unsolvable challenge")
	return ""
}

func outbox(s *Server) *mail.LogSender { return s.mail.(*mail.LogSender) }

var linkRE = regexp.MustCompile(`https://card\.example\.org(/[rp]/[A-Za-z0-9_-]+)`)

func requestForm(s *Server, t *testing.T) url.Values {
	return url.Values{"name": {"Rita Recruiter"}, "company": {"Hire AG"}, "email": {"Rita@Hire.example"},
		"reason": {"recruiting"}, "message": {"Role: Head of Controls"}, "pow": {solvePow(t, s)}}
}

func TestAccessRequestFlow(t *testing.T) {
	s := newTestSite(t)
	s.push.Test = true
	h := s.Handler()
	ctx := context.Background()

	form := do(t, h, "GET", "/en/request?reason=met", nil)
	if form.Code != 200 || !strings.Contains(form.Body.String(), `value="met" required checked`) {
		t.Fatalf("form: %d", form.Code)
	}
	if !strings.Contains(form.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Error("form page needs script-src 'self' for the spam check")
	}
	rec := do(t, h, "POST", "/en/request", requestForm(s, t))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Check your inbox") {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body)
	}
	sent := outbox(s).Sent
	if len(sent) != 1 || sent[0].To != "rita@hire.example" {
		t.Fatalf("verification mail: %+v", sent)
	}
	m := linkRE.FindStringSubmatch(sent[0].Body)
	if m == nil {
		t.Fatalf("no link in %q", sent[0].Body)
	}
	// Not yet in the inbox, and opening the link (as a mail scanner would) does not confirm.
	auth := signedIn(t, s)
	if strings.Contains(do(t, h, "GET", "/owner/inbox", nil, auth).Body.String(), "Rita") {
		t.Error("unverified request in the inbox")
	}
	if rec := do(t, h, "GET", m[1], nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Confirm request") {
		t.Fatalf("confirm page: %d", rec.Code)
	}
	if rec := do(t, h, "POST", m[1], url.Values{}); rec.Code != 200 || !strings.Contains(rec.Body.String(), "request received") {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "POST", m[1], url.Values{}); rec.Code != 404 {
		t.Errorf("magic link reused: %d", rec.Code)
	}
	if len(s.push.Sent) != 1 || !strings.Contains(s.push.Sent[0].Body, "Rita Recruiter (Hire AG)") {
		t.Errorf("push: %+v", s.push.Sent)
	}
	inbox := do(t, h, "GET", "/owner/inbox", nil, auth).Body.String()
	if !strings.Contains(inbox, "Rita Recruiter") || !strings.Contains(inbox, "pending") {
		t.Fatal("inbox lacks the request")
	}
	reqs, _ := s.store.Requests(ctx)
	id := strconv.FormatInt(reqs[0].ID, 10)
	rec = do(t, h, "POST", "/owner/inbox/requests/"+id+"/approve", url.Values{}, auth)
	if rec.Code != http.StatusSeeOther || !strings.HasSuffix(rec.Header().Get("Location"), "?mail=sent") {
		t.Fatalf("approve: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	sent = outbox(s).Sent
	pm := linkRE.FindStringSubmatch(sent[len(sent)-1].Body)
	if pm == nil || !strings.HasPrefix(pm[1], "/p/") {
		t.Fatalf("pass mail: %q", sent[len(sent)-1].Body)
	}
	p, err := s.store.PassByToken(ctx, strings.TrimPrefix(pm[1], "/p/"))
	if err != nil || p.Kind != store.KindRequest || p.Label != "Rita Recruiter, Hire AG" || p.Company != "Hire AG" {
		t.Fatalf("pass: %+v %v", p, err)
	}
	if rec := do(t, h, "POST", "/owner/inbox/requests/"+id+"/approve", url.Values{}, auth); rec.Code != http.StatusConflict {
		t.Errorf("double approve: %d", rec.Code)
	}
}

func TestRequestSpamDefences(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	// No proof of work.
	f := requestForm(s, t)
	f.Del("pow")
	if rec := do(t, h, "POST", "/en/request", f); rec.Code != 400 {
		t.Errorf("missing pow: %d", rec.Code)
	}
	// Honeypot: looks like success, nothing is sent.
	f = requestForm(s, t)
	f.Set("website", "http://spam.example")
	if rec := do(t, h, "POST", "/en/request", f); rec.Code != 200 || len(outbox(s).Sent) != 0 {
		t.Errorf("honeypot: %d, %d mails", rec.Code, len(outbox(s).Sent))
	}
	// Reused proof of work.
	f = requestForm(s, t)
	do(t, h, "POST", "/en/request", f)
	if rec := do(t, h, "POST", "/en/request", f); rec.Code != 400 {
		t.Errorf("reused pow: %d", rec.Code)
	}
	// Cross-origin post.
	if rec := do(t, h, "POST", "/en/request", requestForm(s, t), func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); rec.Code != 400 {
		t.Errorf("cross-origin: %d", rec.Code)
	}
	// Bad email and header injection.
	f = requestForm(s, t)
	f.Set("email", "a@b.example\r\nBcc: x@y.example")
	if rec := do(t, h, "POST", "/en/request", f); rec.Code != 400 {
		t.Errorf("injected email: %d", rec.Code)
	}
	f = requestForm(s, t)
	f.Set("reason", "bribe")
	if rec := do(t, h, "POST", "/en/request", f); rec.Code != 400 {
		t.Errorf("bad reason: %d", rec.Code)
	}
}

func TestRequestRateLimitPerAddress(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	for i := 0; i < 5; i++ {
		f := requestForm(s, t)
		do(t, h, "POST", "/en/request", f, func(r *http.Request) { r.RemoteAddr = "10.0.0." + strconv.Itoa(i+1) + ":1" })
	}
	if n := len(outbox(s).Sent); n != 3 {
		t.Errorf("mails to one address in a day: %d, want 3", n)
	}
}

func TestMagicLinkExpires(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	now := time.Now()
	s.store.SetClock(func() time.Time { return now })
	do(t, h, "POST", "/de/request", requestForm(s, t))
	m := linkRE.FindStringSubmatch(outbox(s).Sent[0].Body)
	if !strings.Contains(outbox(s).Sent[0].Subject, "Bestätige") {
		t.Error("German request should get a German mail")
	}
	now = now.Add(31 * time.Minute)
	if rec := do(t, h, "POST", m[1], url.Values{}); rec.Code != 404 {
		t.Errorf("expired link: %d", rec.Code)
	}
}

func TestDeclineSendsNothing(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	do(t, h, "POST", "/en/request", requestForm(s, t))
	m := linkRE.FindStringSubmatch(outbox(s).Sent[0].Body)
	do(t, h, "POST", m[1], url.Values{})
	reqs, _ := s.store.Requests(ctx)
	auth := signedIn(t, s)
	if rec := do(t, h, "POST", "/owner/inbox/requests/"+strconv.FormatInt(reqs[0].ID, 10)+"/decline", url.Values{}, auth); rec.Code != http.StatusSeeOther {
		t.Fatalf("decline: %d", rec.Code)
	}
	if len(outbox(s).Sent) != 1 {
		t.Error("decline sent mail")
	}
	r, _ := s.store.Request(ctx, reqs[0].ID)
	if r.Status != store.StatusDeclined {
		t.Errorf("status %s", r.Status)
	}
	// Retention: gone after 90 days.
	s.store.SetClock(func() time.Time { return time.Now().Add(91 * 24 * time.Hour) })
	if _, err := s.store.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.Request(ctx, reqs[0].ID); err != store.ErrNotFound {
		t.Errorf("declined request kept: %v", err)
	}
}

func TestReminderAfter48h(t *testing.T) {
	s := newTestSite(t)
	s.cfg.OwnerEmail = "owner@example.org"
	h := s.Handler()
	ctx := context.Background()
	do(t, h, "POST", "/en/request", requestForm(s, t))
	do(t, h, "POST", linkRE.FindStringSubmatch(outbox(s).Sent[0].Body)[1], url.Values{})
	s.push.Remind(ctx)
	if len(outbox(s).Sent) != 1 {
		t.Fatal("reminded too early")
	}
	s.store.SetClock(func() time.Time { return time.Now().Add(49 * time.Hour) })
	s.push.Remind(ctx)
	s.push.Remind(ctx)
	sent := outbox(s).Sent
	if len(sent) != 2 || sent[1].To != "owner@example.org" || !strings.Contains(sent[1].Body, "Rita Recruiter, Hire AG") {
		t.Fatalf("reminder: %+v", sent)
	}
}

func TestContactMessage(t *testing.T) {
	s := newTestSite(t)
	s.push.Test = true
	h := s.Handler()
	f := url.Values{"name": {"Dev Fan"}, "email": {"fan@example.org"}, "message": {"Nice <b>site</b>!"}, "pow": {solvePow(t, s)}}
	if rec := do(t, h, "POST", "/en/contact", f); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Message sent") {
		t.Fatalf("contact: %d", rec.Code)
	}
	if len(s.push.Sent) != 1 {
		t.Error("no push for message")
	}
	auth := signedIn(t, s)
	home := do(t, h, "GET", "/owner/", nil, auth).Body.String()
	if !strings.Contains(home, "Unread messages: 1") {
		t.Error("home lacks unread count")
	}
	inbox := do(t, h, "GET", "/owner/inbox", nil, auth).Body.String()
	if !strings.Contains(inbox, "Nice &lt;b&gt;site&lt;/b&gt;!") {
		t.Error("message not shown escaped")
	}
	if !strings.Contains(do(t, h, "GET", "/owner/", nil, auth).Body.String(), "Unread messages: 0") {
		t.Error("message not marked read")
	}
}

func TestPublicPagesLinkPrivacy(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	card := get(t, h, "/de/").Body.String()
	for _, want := range []string{`href="/de/request"`, `href="/de/privacy"`, `href="/de/contact"`} {
		if !strings.Contains(card, want) {
			t.Errorf("card lacks %s", want)
		}
	}
	priv := get(t, h, "/en/privacy")
	if priv.Code != 200 || !strings.Contains(priv.Body.String(), "90 days") || strings.Contains(priv.Body.String(), "<script") {
		t.Errorf("privacy: %d", priv.Code)
	}
	if rec := get(t, h, "/api/pow"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"signature"`) {
		t.Errorf("pow api: %d", rec.Code)
	}
}

func TestPushSubscribe(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	auth := signedIn(t, s)
	sub := `{"endpoint":"https://push.example/abc","keys":{"p256dh":"BOr","auth":"xyz"}}`
	post := func(body string, d ...func(*http.Request)) int {
		return do(t, h, "POST", "/owner/api/push/subscribe", nil, append(d, func(r *http.Request) {
			r.Body = http.NoBody
			r.Body = nopCloser{strings.NewReader(body)}
			r.Header.Set("Content-Type", "application/json")
		})...).Code
	}
	if c := post(sub); c != http.StatusUnauthorized && c != http.StatusSeeOther && c != http.StatusForbidden {
		t.Errorf("anonymous subscribe: %d", c)
	}
	if c := post(sub, auth); c != 200 {
		t.Fatalf("subscribe: %d", c)
	}
	if c := post(`{"endpoint":"http://insecure.example","keys":{"p256dh":"a","auth":"b"}}`, auth); c != 400 {
		t.Errorf("http endpoint: %d", c)
	}
	subs, _ := s.store.PushSubscriptions(context.Background())
	if len(subs) != 1 {
		t.Errorf("subscriptions: %d", len(subs))
	}
	if rec := do(t, h, "GET", "/owner/api/push/key", nil, auth); !strings.Contains(rec.Body.String(), s.push.PublicKey()) || s.push.PublicKey() == "" {
		t.Error("push key")
	}
}

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

// All wrong fields are marked at once, and what was typed is kept.
func TestFormFieldErrors(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	shown := func(body, field string) bool { return strings.Contains(body, `id="err-`+field+`">`) }
	rec := do(t, h, "POST", "/en/request", url.Values{"name": {"Rita"}, "email": {"nope"}, "pow": {solvePow(t, s)}})
	body := rec.Body.String()
	if rec.Code != 400 || shown(body, "name") || !shown(body, "email") || !shown(body, "reason") || !strings.Contains(body, `value="Rita"`) {
		t.Errorf("request form: %d %s", rec.Code, body)
	}
	rec = do(t, h, "POST", "/de/contact", url.Values{"email": {"a@b.example"}, "pow": {solvePow(t, s)}})
	body = rec.Body.String()
	if rec.Code != 400 || !shown(body, "name") || shown(body, "email") || !shown(body, "message") {
		t.Errorf("contact form: %d %s", rec.Code, body)
	}
}
