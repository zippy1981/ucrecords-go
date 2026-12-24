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

// HasVectors reports whether the database holds at least one vector made with model. A database can
// list a run and leave its vectors out, as a smaller published copy does.
func HasVectors(db *sql.DB, model string) bool {
	var found bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM chunk_vector_blocks WHERE embedding_run_id IN
		(SELECT id FROM embedding_runs WHERE model = ?))`, model).Scan(&found)
	return err == nil && found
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

// SchemaMajor is the major schema version this tool reads. It is stored in the database as PRAGMA
// user_version, and a database with any other major is refused: a major change is one a reader
// relies on. SchemaMinor is the minor this tool was built against, for reference only. A minor is
// additive (a new index, table or view), so every minor of SchemaMajor is read. See CLAUDE.md,
// "Schema versions" in union-county-records.
const (
	SchemaMajor = 4
	SchemaMinor = 0
)

// RequireCurrentSchema returns an error unless the database has the major schema version this tool
// reads. Any minor is accepted. A database with no version (0) predates the stamp, and one with another
// major is from a different schema generation; each message says which side to update.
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
		return fmt.Errorf("the database has no schema version (built before version %d); rebuild it with `ucrecords serve`", SchemaMajor)
	case version < SchemaMajor:
		return fmt.Errorf("the database is schema major version %d and this ucr reads major version %d; rebuild it with `ucrecords serve`", version, SchemaMajor)
	case version > SchemaMajor:
		return fmt.Errorf("the database is schema major version %d and this ucr reads major version %d; update ucr", version, SchemaMajor)
	}
	return nil
}
