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
		return nil, fmt.Errorf("%w at %s; build it with `ucrecords serve` first", ErrNoDatabase, abs)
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

// RequireCurrentSchema returns an error for a database built before the integer-key schema. That
// schema is the one this tool reads: it has the document_info view and integer chunk ids.
func RequireCurrentSchema(db *sql.DB) error {
	if err := RequireTable(db, "document_info"); err != nil {
		return fmt.Errorf("the database is in an older schema (no document_info view); rebuild it with a current `ucrecords serve`")
	}
	return nil
}
