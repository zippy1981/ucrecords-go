package mcpserver

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// createOld writes a database with no document_info view, as the schema before integer keys had.
func createOld(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE documents (sha256 TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
}
