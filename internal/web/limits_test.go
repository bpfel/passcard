package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
)

// The Referer header is whatever a visitor sends: it must not fill the disk.
func TestReferringSitesAreBounded(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	for i := 0; i < 260; i++ {
		get(t, h, "/en/", "Referer", fmt.Sprintf("https://site%d.example/", i))
	}
	get(t, h, "/en/", "Referer", "https://site0.example/")
	counts, err := s.store.Counts(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	n := map[string]int{}
	for _, c := range counts {
		if strings.HasPrefix(c.Key, "ref:") {
			n[c.Key] = c.N
		}
	}
	if len(n) != 201 || n["ref:other"] != 60 || n["ref:site0.example"] != 2 {
		t.Errorf("%d sites, other %d, first %d", len(n), n["ref:other"], n["ref:site0.example"])
	}
}

func from(ip string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = ip + ":1" }
}

// One visitor can't use up the confirmation mails for everyone.
func TestRequestsPerVisitorAreLimited(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	send := func(ip string, i int) int {
		f := requestForm(s, t)
		f.Set("email", fmt.Sprintf("p%d@hire.example", i))
		return do(t, h, "POST", "/en/request", f, from(ip)).Code
	}
	for i := 0; i < 8; i++ {
		send("203.0.113.1", i)
	}
	if n := len(outbox(s).Sent); n != 5 {
		t.Errorf("%d mails for one visitor", n)
	}
	if c := send("203.0.113.2", 99); c != http.StatusOK {
		t.Errorf("the next visitor got %d", c)
	}
}

func messageForm(s *Server, t *testing.T, name string) url.Values {
	f := requestForm(s, t)
	f.Set("name", name)
	f.Set("message", "Hello there")
	return f
}

func TestMessagesAreLimited(t *testing.T) {
	s := newTestSite(t)
	h := s.Handler()
	ctx := context.Background()
	if c := do(t, h, "POST", "/en/contact", messageForm(s, t, "Bob\n\nSign in:\thttps://evil.example"), from("203.0.113.1")).Code; c != http.StatusOK {
		t.Fatalf("message: %d", c)
	}
	if m, _ := s.store.Messages(ctx); len(m) != 1 || m[0].Name != "Bob Sign in: https://evil.example" {
		t.Errorf("name: %+v", m[0])
	}
	for i := 0; i < maxMessagesPerDay; i++ {
		_ = s.store.NewMessage(ctx, &store.Message{Lang: "en", Name: "x", Email: "x@x.example", Body: "x"})
	}
	if c := do(t, h, "POST", "/en/contact", messageForm(s, t, "Eve"), from("203.0.113.2")).Code; c != http.StatusBadRequest {
		t.Errorf("message no. %d: %d", maxMessagesPerDay+2, c)
	}
}

func TestLimiterForgetsQuietVisitors(t *testing.T) {
	l := newLimiter(60, 2)
	l.allow("a")
	l.allow("b")
	l.m["a"].last = time.Now().Add(-time.Minute)
	l.sweep()
	if _, ok := l.m["a"]; ok || len(l.m) != 1 {
		t.Errorf("after the sweep: %v", l.m)
	}
}

func TestExtraHidesDotFolders(t *testing.T) {
	s := newTestSite(t)
	files := fstest.MapFS{"index.html": {Data: []byte("hi")}, "a/b.txt": {Data: []byte("b")}, ".git/config": {Data: []byte("secret")}, "a/.x/c": {Data: []byte("secret")}, ".env": {Data: []byte("secret")}}
	h := s.extra("en", content.Extra{ID: "x", Public: true}, files)
	for name, want := range map[string]int{"a/b.txt": 200, ".git/config": 404, "a/.x/c": 404, ".env": 404} {
		req := httptest.NewRequest("GET", "/en/x/x/"+name, nil)
		req.SetPathValue("file", name)
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != want {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
}
