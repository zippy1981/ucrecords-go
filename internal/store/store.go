// Package store opens the published ucrecords SQLite database for reading only.
//
// The database is built by the Python pipeline (union-county-records, `ucrecords serve`).
// This package never creates, migrates or writes it: a missing file is an error, not a new
// empty database, and the connection refuses writes at the SQLite level as well.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver with FTS5; no cgo
)

// ErrNoDatabase means the database file is absent or empty.
var ErrNoDatabase = errors.New("no database")

// Open opens an existing database read-only. It fails without creating anything when the
// file is missing or empty.
func Open(path string) (*sql.DB, error) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		// Report the absolute path, so the message says exactly which file is missing.
		abs, absErr := filepath.Abs(path)
		if absErr != nil {
			abs = path
		}
		return nil, fmt.Errorf("%w at %s", ErrNoDatabase, abs)
	}
	// query_only is set per connection, so it holds for every connection the pool opens.
	db, err := sql.Open("sqlite", path+"?_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// HasEmbeddingRun reports whether the database holds vectors made with model.
func HasEmbeddingRun(db *sql.DB, model string) bool {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM embedding_runs WHERE model = ?`, model).Scan(&n)
	return err == nil && n > 0
}

// RequireTable returns an error unless the named table or view exists.
func RequireTable(db *sql.DB, name string) error {
	var count int
	err := db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?`, name,
	).Scan(&count)
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("the database has no %s; rebuild it with `ucrecords serve`", name)
	}
	return nil
}

// SchemaVersion is the schema version this tool reads. It is the number in schema/VERSION of
// union-county-records, stored in the database as PRAGMA user_version.
const SchemaVersion = 3

// RequireCurrentSchema returns an error unless the database is at the schema version this tool reads.
// A database built before the version stamp has no version (0), and one from a newer build has a
// higher number; both say which side to update.
func RequireCurrentSchema(db *sql.DB) error {
	if err := RequireTable(db, "document_info"); err != nil {
		return fmt.Errorf("the database is in an older schema (no document_info view); rebuild it with a current `ucrecords serve`")
	}
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	switch {
	case version == 0:
		return fmt.Errorf("the database has no schema version (built before version %d); rebuild it with `ucrecords serve`", SchemaVersion)
	case version < SchemaVersion:
		return fmt.Errorf("the database is schema version %d and this ucr reads version %d; rebuild it with `ucrecords serve`", version, SchemaVersion)
	case version > SchemaVersion:
		return fmt.Errorf("the database is schema version %d and this ucr reads version %d; update ucr", version, SchemaVersion)
	}
	return nil
}
