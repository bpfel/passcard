package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// BackupsDir is the directory inside the data directory that holds the
// daily copies of the database.
const BackupsDir = "backups"

// BackupsKept is how many daily copies are kept.
const BackupsKept = 14

// Backup writes today's copy of the database to dir/backups, unless there is
// one already, and deletes the oldest copies beyond BackupsKept. It returns
// the new file, or "" if there was nothing to do.
//
// The copy is a complete database in one file. It holds the same secrets as
// the original, so only this user can read it.
func (s *Store) Backup(ctx context.Context, dir string) (string, error) {
	dir = filepath.Join(dir, BackupsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "passcard-"+s.now().UTC().Format("2006-01-02")+".sqlite3")
	if _, err := os.Stat(path); err == nil {
		return "", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Written under another name first: a file with the final name is complete.
	// Creating it here, empty, sets its permissions before any data is in it.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, nil, 0o600); err != nil { // also empties a leftover
		return "", err
	}
	defer os.Remove(tmp)
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		return "", fmt.Errorf("copy database: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, pruneBackups(dir)
}

func pruneBackups(dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "passcard-????-??-??.sqlite3"))
	if err != nil {
		return err
	}
	slices.Sort(files) // by date
	for len(files) > BackupsKept {
		if err := os.Remove(files[0]); err != nil {
			return err
		}
		files = files[1:]
	}
	return nil
}
