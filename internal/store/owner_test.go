package store

import (
	"context"
	"testing"
	"time"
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
	tok, err := s.NewOwnerSession(ctx, "ua")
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
