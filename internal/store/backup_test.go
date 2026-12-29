package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackup(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	day := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return day })
	if err := s.SetSetting(ctx, "k", []byte("first day")); err != nil {
		t.Fatal(err)
	}
	// A crash may leave a half-written file behind.
	if err := os.MkdirAll(filepath.Join(dir, BackupsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, BackupsDir, "passcard-2026-12-01.sqlite3.tmp"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}

	path, err := s.Backup(ctx, dir)
	if err != nil || filepath.Base(path) != "passcard-2026-12-01.sqlite3" {
		t.Fatalf("backup: %q %v", path, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi.Mode(), err)
	}
	if again, err := s.Backup(ctx, dir); again != "" || err != nil {
		t.Errorf("second backup on one day: %q %v", again, err)
	}

	// The copy works as a database, and holds what was there that day.
	if err := s.SetSetting(ctx, "k", []byte("later")); err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restored, "passcard.sqlite3"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if v, err := r.Setting(ctx, "k"); string(v) != "first day" || err != nil {
		t.Errorf("restored: %q %v", v, err)
	}

	for range 20 {
		day = day.AddDate(0, 0, 1)
		if _, err := s.Backup(ctx, dir); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, BackupsDir, "*"))
	if len(files) != BackupsKept || filepath.Base(files[0]) != "passcard-2026-12-08.sqlite3" {
		t.Errorf("kept %d, oldest %s", len(files), files[0])
	}
}
