package store

import (
	"context"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := OpenFile(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOwnerSessions(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	tok, err := s.NewOwnerSession(ctx, []byte("key"), "ua")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ValidOwnerSession(ctx, tok); !ok {
		t.Fatal("fresh session should be valid")
	}
	if ok, _ := s.ValidOwnerSession(ctx, tok+"x"); ok {
		t.Fatal("wrong token accepted")
	}
	if ok, _ := s.ValidOwnerSession(ctx, ""); ok {
		t.Fatal("empty token accepted")
	}
	now = now.Add(OwnerSessionTTL + time.Second)
	if ok, _ := s.ValidOwnerSession(ctx, tok); ok {
		t.Fatal("expired session accepted")
	}
	now = now.Add(-OwnerSessionTTL)
	_ = s.EndOwnerSession(ctx, tok)
	if ok, _ := s.ValidOwnerSession(ctx, tok); ok {
		t.Fatal("ended session accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	codes, err := s.NewRecoveryCodes(ctx, 10)
	if err != nil || len(codes) != 10 {
		t.Fatal(codes, err)
	}
	if len(codes[0]) != 19 {
		t.Errorf("code format %q", codes[0])
	}
	// Codes work once, and spacing or case do not matter.
	if ok, _ := s.UseRecoveryCode(ctx, " "+codes[3]+" "); !ok {
		t.Fatal("valid code rejected")
	}
	if ok, _ := s.UseRecoveryCode(ctx, codes[3]); ok {
		t.Fatal("code accepted twice")
	}
	if ok, _ := s.UseRecoveryCode(ctx, "aaaa-bbbb-cccc-dddd"); ok {
		t.Fatal("made-up code accepted")
	}
	// New codes replace the old ones.
	if _, err := s.NewRecoveryCodes(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UseRecoveryCode(ctx, codes[4]); ok {
		t.Fatal("old code still works after regeneration")
	}
}

func TestSetupCode(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	c1, _ := s.SetupCode(ctx)
	c2, _ := s.SetupCode(ctx)
	if c1 == "" || c1 != c2 {
		t.Fatalf("setup code should be stable until used: %q %q", c1, c2)
	}
	if ok, _ := s.CheckSetupCode(ctx, c1); !ok {
		t.Fatal("setup code rejected")
	}
	if ok, _ := s.CheckSetupCode(ctx, "nope"); ok {
		t.Fatal("wrong setup code accepted")
	}
}

func TestMigrationsIdempotent(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
}

// Removing the passkey of a lost device must end its access at once.
func TestRemovedPasskeySignsOut(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	sessions := map[string]string{}
	for _, id := range []string{"laptop", "phone"} {
		if err := s.AddOwnerCredential(ctx, id, &webauthn.Credential{ID: []byte(id)}); err != nil {
			t.Fatal(err)
		}
		sessions[id], _ = s.NewOwnerSession(ctx, []byte(id), id)
		if err := s.AddPushSubscription(ctx, PushSubscription{Endpoint: "https://push.example/" + id}, sessions[id], id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteOwnerCredential(ctx, []byte("phone")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ValidOwnerSession(ctx, sessions["phone"]); ok {
		t.Error("the lost phone is still signed in")
	}
	if ok, _ := s.ValidOwnerSession(ctx, sessions["laptop"]); !ok {
		t.Error("the other device was signed out")
	}
	if subs, _ := s.PushSubscriptions(ctx); len(subs) != 1 || subs[0].Endpoint != "https://push.example/laptop" {
		t.Errorf("notifications go to %+v", subs)
	}
	if err := s.EndAllOwnerSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if subs, _ := s.PushSubscriptions(ctx); len(subs) != 0 {
		t.Error("notifications continue after recovery")
	}
}

func TestPassLogIsBounded(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	p, _ := s.NewPass(ctx, "Rita", "", KindManual, "", time.Time{})
	v, err := s.OpenPass(ctx, p, "ua", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := s.HolderBySession(ctx, v.Session)
	record := func(n int) int {
		for i := 0; i < n; i++ {
			if err := s.Record(ctx, h, "view", "/en/", "", ""); err != nil {
				t.Fatal(err)
			}
		}
		e, _ := s.PassEvents(ctx, p.ID, 5000)
		return len(e)
	}
	if n := record(MaxEventsPerDay + 50); n != MaxEventsPerDay {
		t.Errorf("%d events in a day", n)
	}
	now = now.Add(25 * time.Hour)
	if n := record(1); n != MaxEventsPerDay+1 {
		t.Errorf("the next day is not logged: %d", n)
	}
	for i := 0; i < MaxDevicesPerDay; i++ {
		if _, err = s.OpenPass(ctx, p, "ua", "", nil); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err = s.OpenPass(ctx, p, "ua", "", nil); err != ErrTooMany {
		t.Errorf("unlimited devices: %v", err)
	}
}

func TestRevokePool(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	used, _ := s.NewPass(ctx, "Rita", "", KindInPerson, "", time.Time{})
	old, _ := s.FillPool(ctx)
	if err := s.RevokePool(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range old {
		if p, _ = s.Pass(ctx, p.ID); p.Valid(s.Now()) {
			t.Error("an old offline Pass still works")
		}
	}
	if p, _ := s.Pass(ctx, used.ID); !p.Valid(s.Now()) {
		t.Error("a Pass in use was revoked")
	}
	if fresh, _ := s.FillPool(ctx); len(fresh) != PoolSize || fresh[0].ID == old[0].ID {
		t.Error("the pool was not refilled")
	}
}

// After a recovery only the new passkey works; the Owner is never without one.
func TestRecoveryReplacesPasskeys(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	for _, id := range []string{"laptop", "lost phone"} {
		if err := s.AddOwnerCredential(ctx, id, &webauthn.Credential{ID: []byte(id)}); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := s.NewOwnerSession(ctx, []byte("laptop"), "laptop")
	if err := s.ReplaceOwnerCredentials(ctx, "new phone", &webauthn.Credential{ID: []byte("new phone")}); err != nil {
		t.Fatal(err)
	}
	creds, _ := s.OwnerCredentials(ctx)
	if len(creds) != 1 || string(creds[0].Credential.ID) != "new phone" {
		t.Errorf("passkeys after recovery: %+v", creds)
	}
	if ok, _ := s.ValidOwnerSession(ctx, old); ok {
		t.Error("a session from before the recovery still works")
	}
}
