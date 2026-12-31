package store

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Migration 7 gives Passes from access requests the company typed there.
func TestCompanyBackfill(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.NewPass(ctx, "Rita, Hire AG", "", KindRequest, "", time.Time{})
	b, _ := s.NewPass(ctx, "Bob, Other AG", "", KindManual, "", time.Time{})
	for _, q := range []string{
		`INSERT INTO requests (lang, name, email, company, reason, status, created_at, pass_id) VALUES ('en', 'Rita', 'r@example.org', 'Hire AG', 'job', 'approved', 1, 1)`,
		`ALTER TABLE passes DROP COLUMN company`,
		`ALTER TABLE push_subscriptions DROP COLUMN session_hash`, // migration 8 adds it again
		`UPDATE schema_version SET version = 6`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[int64]string{a.ID: "Hire AG", b.ID: ""} {
		if p, err := s.Pass(ctx, id); err != nil || p.Company != want {
			t.Errorf("Pass %d: %+v %v, want company %q", id, p, err, want)
		}
	}
}

// An approved request lives as long as the log of its Pass, not longer.
func TestApprovedRequestsAreDeleted(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	r := &Request{Lang: "en", Name: "Rita", Email: "rita@hire.example", Reason: "project"}
	tok, err := s.NewRequest(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.VerifyRequest(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	_, p, err := s.ApproveRequest(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	left := func() bool { _, _ = s.Cleanup(ctx); _, err := s.Request(ctx, v.ID); return err == nil }
	now = now.Add(2 * 365 * 24 * time.Hour)
	if !left() {
		t.Fatal("deleted while the Pass is valid")
	}
	if err := s.RevokePass(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(89 * 24 * time.Hour)
	if !left() {
		t.Error("deleted before 90 days")
	}
	now = now.Add(2 * 24 * time.Hour)
	if left() {
		t.Error("still there after 90 days")
	}
}

func TestSigningOutStopsNotifications(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, _ := s.NewOwnerSession(ctx, []byte("key"), "ua")
	b, _ := s.NewOwnerSession(ctx, []byte("key"), "ua")
	for tok, e := range map[string]string{a: "https://push.example/a", b: "https://push.example/b"} {
		if err := s.AddPushSubscription(ctx, PushSubscription{Endpoint: e, P256dh: "p", Auth: "a"}, tok, "ua"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EndOwnerSession(ctx, a); err != nil {
		t.Fatal(err)
	}
	if subs, _ := s.PushSubscriptions(ctx); len(subs) != 1 || subs[0].Endpoint != "https://push.example/b" {
		t.Errorf("left: %+v", subs)
	}
}

func TestDatabaseFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fi, err := os.Stat(filepath.Join(dir, "passcard.sqlite3"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
}

// A view updates the Pass that was used, not the one whose id equals the device's.
func TestRecordUpdatesItsOwnPass(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	p, _ := s.NewPass(ctx, "Rita", "", KindManual, "", time.Time{})
	other, _ := s.NewPass(ctx, "Other", "", KindManual, "", time.Time{})
	// other's device comes first, so p's device gets other's id.
	if _, err := s.OpenPass(ctx, other, "ua", "", nil); err != nil {
		t.Fatal(err)
	}
	v, err := s.OpenPass(ctx, p, "ua", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := s.HolderBySession(ctx, v.Session)
	if h.DeviceID != other.ID {
		t.Fatalf("device %d, want %d for this test", h.DeviceID, other.ID)
	}
	opened, _ := s.Pass(ctx, other.ID)
	now = now.Add(time.Hour)
	if err := s.Record(ctx, h, "view", "/en/", "", ""); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Pass(ctx, p.ID)
	if !got.LastUsedAt.Equal(now) {
		t.Errorf("Pass last used %v, want %v", got.LastUsedAt, now)
	}
	if o, _ := s.Pass(ctx, other.ID); !o.LastUsedAt.Equal(opened.LastUsedAt) {
		t.Errorf("an unrelated Pass was marked as used at %v", o.LastUsedAt)
	}
}

// An offline Pass labeled before anyone opened it still expires.
func TestLabeledPoolPassExpires(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	pool, err := s.FillPool(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := pool[0]
	if err := s.UpdatePass(ctx, p.ID, "Rita", "", "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Pass(ctx, p.ID)
	if got.Kind != KindInPerson || !got.ExpiresAt.Equal(now.Add(InPersonTTL)) {
		t.Errorf("labeled pool Pass: kind %s, expires %v", got.Kind, got.ExpiresAt)
	}
	// Labeling it again keeps that expiry; a Pass outside the pool may still never expire.
	if err := s.UpdatePass(ctx, p.ID, "Rita B.", "", "", got.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	m, _ := s.NewPass(ctx, "Bob", "", KindManual, "", time.Time{})
	if err := s.UpdatePass(ctx, m.ID, "Bob B.", "", "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Pass(ctx, m.ID); !got.ExpiresAt.IsZero() {
		t.Errorf("manual Pass got an expiry: %v", got.ExpiresAt)
	}
}

// Requests that arrive together issue one Pass per request and no more than
// PoolSize offline Passes.
func TestConcurrentActionsAreAtomic(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	tok, _ := s.NewRequest(ctx, &Request{Lang: "en", Name: "Rita", Email: "rita@hire.example", Reason: "project"})
	v, err := s.VerifyRequest(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	approved := 0
	for range 8 {
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = s.FillPool(ctx) }()
		go func() {
			defer wg.Done()
			if _, _, err := s.ApproveRequest(ctx, v.ID); err == nil {
				mu.Lock()
				approved++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if pool, _ := s.Pool(ctx); len(pool) != PoolSize {
		t.Errorf("%d offline Passes, want %d", len(pool), PoolSize)
	}
	passes, _ := s.Passes(ctx)
	if approved != 1 || len(passes) != 1 {
		t.Errorf("approved %d times, %d Passes issued", approved, len(passes))
	}
}
