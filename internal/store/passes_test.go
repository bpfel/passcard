package store

import (
	"context"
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
