package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type countingReader struct{ n int64 }

func (c *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	c.n += int64(len(p))
	if c.n > 50<<20 {
		return 0, io.EOF
	}
	return len(p), nil
}

// A stranger must not be able to fill the server's memory or disk.
func TestHugeBodies(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/owner/setup", "/owner/recover", "/owner/api/login/finish", "/en/request", "/en/contact", "/owner/passes"} {
		for _, declared := range []int64{50 << 20, -1} { // announced, and streamed without a length
			body := &countingReader{}
			head := "--x\r\nContent-Disposition: form-data; name=\"f\"; filename=\"f\"\r\n\r\n"
			req := httptest.NewRequest("POST", path, io.MultiReader(strings.NewReader(head), body))
			req.ContentLength = declared
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			req.Header.Set("Origin", "https://card.example.org")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if body.n > 1<<20 || rec.Code < 400 {
				t.Errorf("%s (length %d): read %d bytes, status %d", path, declared, body.n, rec.Code)
			}
		}
	}
}

// The confirmation mail goes to an address anyone can type in.
func TestConfirmationMailCannotCarrySpam(t *testing.T) {
	for _, lang := range []string{"en", "de"} {
		s := newTestSite(t)
		f := requestForm(s, t)
		f.Set("name", "You won, see https://evil.example")
		f.Set("company", "https://evil.example")
		f.Set("message", "https://evil.example")
		do(t, s.Handler(), "POST", "/"+lang+"/request", f)
		sent := outbox(s).Sent
		if len(sent) != 1 {
			t.Fatalf("%d mails", len(sent))
		}
		if all := sent[0].Subject + sent[0].Body; strings.Contains(all, "evil") || strings.Contains(all, "%!") || !linkRE.MatchString(all) {
			t.Errorf("mail: %q", all)
		}
	}
}

func TestConfirmationMailsAreLimited(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	for i := 0; i < 40; i++ {
		f := requestForm(s, t)
		f.Set("email", fmt.Sprintf("p%d@hire.example", i))
		do(t, h, "POST", "/en/request", f, func(r *http.Request) { r.RemoteAddr = fmt.Sprintf("203.0.113.%d:1", i) })
	}
	if n := len(outbox(s).Sent); n != 30 {
		t.Errorf("%d confirmation mails sent", n)
	}
}

func TestReplaceOfflinePasses(t *testing.T) {
	s := newTestSite(t)
	h, auth := s.Handler(), signedIn(t, s)
	old, _ := s.store.FillPool(context.Background())
	if rec := do(t, h, "POST", "/owner/share/pool/replace", url.Values{}); rec.Code != http.StatusUnauthorized {
		t.Errorf("without session: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/owner/share/pool/replace", url.Values{}, auth); rec.Code != http.StatusSeeOther {
		t.Fatalf("replace: %d", rec.Code)
	}
	if rec := get(t, h, "/p/"+old[0].Token); rec.Code != http.StatusNotFound {
		t.Errorf("old offline Pass: %d", rec.Code)
	}
	if body := do(t, h, "GET", "/owner/share/pool", nil, auth).Body.String(); strings.Count(body, "Offline Pass #") != 5 {
		t.Error("no fresh offline Passes")
	}
}

func TestLimiterIsBounded(t *testing.T) {
	l := newLimiter(1, 2)
	l.allow("known")
	for i := 0; i < maxBuckets*3; i++ {
		l.allow(fmt.Sprint(i))
	}
	if len(l.m) > maxBuckets+1 {
		t.Errorf("%d buckets", len(l.m))
	}
	if l.allow("newcomer") {
		t.Error("a flood lifts the limit for new addresses")
	}
	if !l.allow("known") || l.allow("known") {
		t.Error("a known address lost its own limit")
	}
}

func TestRateKeyGroupsIPv6(t *testing.T) {
	key := func(addr string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return rateKey(r)
	}
	if key("[2001:db8:1:2::1]:1") != key("[2001:db8:1:2:ffff::9]:1") || key("[2001:db8:1:2::1]:1") == key("[2001:db8:1:3::1]:1") {
		t.Error("IPv6 addresses of one network must share a limit")
	}
	if key("203.0.113.1:1") == key("203.0.113.2:1") {
		t.Error("IPv4 addresses must not share a limit")
	}
}
