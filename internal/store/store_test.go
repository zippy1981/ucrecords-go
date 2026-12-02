package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMissingFileDoesNotCreateIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.sqlite")
	_, err := Open(path)
	if !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("Open(missing) error = %v, want ErrNoDatabase", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("Open created %s; it must never create the database", path)
	}
}

func TestOpenEmptyFileIsNoDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.sqlite")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("Open(empty) error = %v, want ErrNoDatabase", err)
	}
}

func TestOpenRefusesWrites(t *testing.T) {
	db, err := Open(seedFile(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE should_not_exist (x INTEGER)`); err == nil {
		t.Fatal("write succeeded on a database opened by Open; it must be read-only")
	}
}

func TestRequireTable(t *testing.T) {
	db, err := Open(seedFile(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := RequireTable(db, "documents"); err != nil {
		t.Fatalf("documents: %v", err)
	}
	if err := RequireTable(db, "no_such_table"); err == nil {
		t.Fatal("RequireTable accepted a missing table")
	}
}

// seedFile makes a one-table database file so Open has something real to open. Open itself
// refuses a missing file, so the file is created with the raw driver first.
func seedFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seed.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE documents (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMissingDatabaseErrorShowsAbsolutePath(t *testing.T) {
	_, err := Open("relative-missing.sqlite")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(mustWd(t), "relative-missing.sqlite")) {
		t.Fatalf("error = %v, want the absolute path", err)
	}
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}
