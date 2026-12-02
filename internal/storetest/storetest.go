// Package storetest builds small synthetic published databases for tests. The records are
// invented: they name example towns and example.org links, never real residents or files.
package storetest

import (
	"database/sql"
	"encoding/binary"
	"math"
	"path/filepath"
	"strings"
	"testing"

	_ "embed"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// blob encodes an embedding the way the pipeline stores it: float32, little-endian.
func blob(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

// Model is the embedding model name used in the fixture, with 3 dimensions.
const Model = "test-embed"

// New creates a database file in a temporary folder and returns its path.
//
// It holds two governments, three documents (one with no posted date), their pages and chunks,
// the full-text indexes, and vectors for each chunk in Model.
func New(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	for _, stmt := range fixtureSQL() {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("fixture %q: %v", stmt, err)
		}
	}
	// Chunk vectors: chunk id -> embedding.
	vectors := map[string][]float32{
		"aa11:0000": {1, 0, 0},
		"aa11:0001": {0, 1, 0},
		"bb22:0000": {0.9, 0.1, 0},
	}
	for id, v := range vectors {
		if _, err := db.Exec(
			`INSERT INTO chunk_embeddings (chunk_id, model, embedding) VALUES (?, ?, ?)`,
			id, Model, blob(v),
		); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// Fake content addresses: 64 hex digits, distinguishable by their first four.
var hashes = strings.NewReplacer(
	"SHA_AA", "aa11"+strings.Repeat("0", 60),
	"SHA_BB", "bb22"+strings.Repeat("0", 60),
	"SHA_CC", "cc33"+strings.Repeat("0", 60),
)

func fixtureSQL() []string {
	out := make([]string, len(fixture))
	for i, stmt := range fixture {
		out[i] = hashes.Replace(stmt)
	}
	return out
}

var fixture = []string{
	`INSERT INTO governments (id, name, type, platform) VALUES
		('example-town', 'Township of Example', 'township', 'civicplus_agendacenter'),
		('example-city', 'City of Sample', 'city', 'wordpress')`,

	`INSERT INTO documents (sha256, ext, bytes, government_id, body, kind, meeting_date, title,
		source_url, fetched_at, page_count, text_source, posted_at, source_json) VALUES
		('SHA_AA',
		 'pdf', 1000, 'example-town', 'Township Committee', 'minutes', '2026-03-02',
		 'Minutes | March 2', 'https://example.org/minutes-0302.pdf', '2026-03-10T00:00:00Z', 2,
		 'text_layer', '2026-03-05T09:00:00', NULL),
		('SHA_BB',
		 'pdf', 2000, 'example-city', 'City Council', 'agenda', '2026-04-01',
		 'Agenda April 1', 'https://example.org/agenda-0401.pdf', '2026-04-02T00:00:00Z', 1,
		 'text_layer', NULL, NULL),
		('SHA_CC',
		 'pdf', 3000, 'example-town', 'Township Committee', 'agenda', '2026-02-02',
		 'Agenda February 2', 'https://example.org/agenda-0202.pdf', '2026-02-03T00:00:00Z', 1,
		 'text_layer', '2026-01-30T12:00:00', NULL)`,

	`INSERT INTO pages (document_sha256, page_no, page_text, text_source) VALUES
		('SHA_AA', 1,
		 'The committee discussed the bike lane on Main Street.', 'text_layer'),
		('SHA_AA', 2,
		 'Resolution adopted by roll call.', 'text_layer'),
		('SHA_BB', 1,
		 'Agenda item: bike lane ordinance, first reading.', 'text_layer'),
		('SHA_CC', 1,
		 'Agenda item: budget introduction.', 'text_layer')`,

	`INSERT INTO pages_fts (pages_fts) VALUES ('rebuild')`,

	`INSERT INTO embedding_runs (model, dimensions, doc_prefix, query_prefix) VALUES
		('test-embed', 3, 'search_document: ', 'search_query: ')`,

	`INSERT INTO chunks (id, document_sha256, chunk_no, page_start, page_end, char_start, char_end,
		chunk_text) VALUES
		('aa11:0000', 'SHA_AA',
		 0, 1, 1, 0, 56, 'The committee discussed the bike lane on Main Street.'),
		('aa11:0001', 'SHA_AA',
		 1, 2, 2, 57, 90, 'Resolution adopted by roll call.'),
		('bb22:0000', 'SHA_BB',
		 0, 1, 1, 0, 45, 'Agenda item: bike lane ordinance, first reading.')`,

	`INSERT INTO chunks_fts (chunks_fts) VALUES ('rebuild')`,
}
