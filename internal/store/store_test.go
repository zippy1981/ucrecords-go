package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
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

func TestRequireCurrentSchemaChecksTheVersion(t *testing.T) {
	path := storetest.New(t)
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := RequireCurrentSchema(db); err != nil {
		t.Fatalf("a fixture at the current version should pass: %v", err)
	}

	// Each wrong version is refused, and the message says which side to update.
	writable, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()
	for _, tc := range []struct {
		version int
		want    string
	}{
		{0, "no schema version"},
		{1, fmt.Sprintf("major version 1 and this ucr reads major version %d", SchemaMajor)},
		{SchemaMajor + 1, "update ucr"},
	} {
		if _, err := writable.Exec(fmt.Sprintf("PRAGMA user_version = %d", tc.version)); err != nil {
			t.Fatal(err)
		}
		fresh, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		err = RequireCurrentSchema(fresh)
		fresh.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("version %d: want an error containing %q, got %v", tc.version, tc.want, err)
		}
	}
}

// Only the major version is checked: a database of this major with a newer minor is read, and a
// database of another major is refused, with both majors in the message.
func TestRequireCurrentSchemaChecksOnlyTheMajor(t *testing.T) {
	path := storetest.New(t)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("UPDATE schema_info SET minor = 9"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := RequireCurrentSchema(db); err != nil {
		t.Errorf("a newer minor of the same major should be read: %v", err)
	}
	for _, major := range []int{2, SchemaMajor + 1} {
		if _, err := raw.Exec(fmt.Sprintf("PRAGMA user_version = %d", major)); err != nil {
			t.Fatal(err)
		}
		fresh, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		err = RequireCurrentSchema(fresh)
		fresh.Close()
		want := fmt.Sprintf("major version %d and this ucr reads major version %d", major, SchemaMajor)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("major %d: error = %v; want %q", major, err, want)
		}
	}
}
