// Package storetest builds small synthetic published databases for tests. The records are
// invented: they name example towns and example.org links, never real residents or files.
package storetest

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	_ "embed"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed lookups.sql
var lookups string

// Model is the embedding model name used in the fixture, with 3 dimensions.
const Model = "test-embed"

// SchemaMajor and SchemaMinor are the schema version the fixture is built at. It matches
// schema/VERSION in union-county-records.
const (
	SchemaMajor = 3
	SchemaMinor = 1
)

// SmallModel and SmallSet name a second embedding run on a second chunk set, added by AddSmallSet.
const (
	SmallModel = "test-small"
	SmallSet   = "minilm-256"
)

// AddSmallSet adds the second chunk set and its run to a database from New: one chunk with a header
// on set minilm-256, embedded with SmallModel in 3 dimensions. The chunk is invented.
func AddSmallSet(t testing.TB, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stmts := []string{
		`INSERT INTO chunk_sets (id, name, target_chars, overlap_chars, header, split, chunker_version) VALUES
			(2, 'minilm-256', 768, 200, 'meeting', 'turn-sentence-space', 1)`,
		`INSERT INTO embedding_runs (id, model, chunk_set_id, dimensions, doc_prefix, query_prefix) VALUES
			(2, 'test-small', 2, 3, '', '')`,
		`INSERT INTO chunks (id, chunk_set_id, chunk_key, document_id, chunk_no, page_start, page_end,
			char_start, char_end, chunk_text) VALUES
			(4, 2, 'SHA_BB:0000', 2, 0, 1, 1, 0, 45,
			 'Example City | City Council | 2026-04-01 | Agenda April 1' || char(10) || 'Agenda item: bike lane ordinance, first reading.')`,
		`INSERT INTO chunks_fts (chunks_fts) VALUES ('rebuild')`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("add small set: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO chunk_embeddings (chunk_id, embedding_run_id, embedding) VALUES (4, 2, ?)`,
		blob([]float32{0.9, 0.1, 0})); err != nil {
		t.Fatal(err)
	}
}

// blob encodes an embedding the way the pipeline stores it: float32, little-endian.
func blob(v []float32) []byte {
	out := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

// New creates a database file in a temporary folder and returns its path.
//
// It holds two governments, two meetings, three documents, their pages and chunks, the
// full-text indexes, and an embedding for each chunk in Model. The schema is the current one
// (integer keys, document_info view).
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
	if _, err := db.Exec(lookups); err != nil {
		t.Fatalf("apply lookups: %v", err)
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaMajor)); err != nil {
		t.Fatalf("set schema version: %v", err)
	}
	if _, err := db.Exec(fmt.Sprintf("INSERT INTO schema_info (id, major, minor) VALUES (1, %d, %d)", SchemaMajor, SchemaMinor)); err != nil {
		t.Fatalf("set schema version: %v", err)
	}
	for _, stmt := range fixtureSQL() {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("fixture %q: %v", stmt, err)
		}
	}
	// Embedding per chunk id (chunk ids are integers in the current schema).
	vectors := map[int]([]float32){
		1: {1, 0, 0},     // aa11 page 1, "bike lane on Main Street"
		2: {0, 1, 0},     // aa11 page 2, "roll call"
		3: {0.9, 0.1, 0}, // bb22, "bike lane ordinance"
	}
	for id, v := range vectors {
		if _, err := db.Exec(
			`INSERT INTO chunk_embeddings (chunk_id, embedding_run_id, embedding) VALUES (?, 1, ?)`,
			id, blob(v),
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

// The lookup ids used here: government_type 5 township, 2 city; platform 1 civicplus_agendacenter,
// 11 wordpress; document_kind 1 agenda, 2 minutes; text_source 1 text_layer; meeting_type 6 Regular,
// 1 Official.
var fixture = []string{
	`INSERT INTO governments (id, slug, name, government_type_id, platform_id, status) VALUES
		(1, 'example-town', 'Township of Example', 5, 1, 'working'),
		(2, 'example-city', 'City of Sample', 2, 11, 'working'),
		(4, 'example-village', 'Village of Pending', 4, 3, 'pending')`,

	`INSERT INTO meetings (id, meeting_key, government_id, body, meeting_date, meeting_type_id, platform_key) VALUES
		(1, 'example-town:township-committee:2026-03-02', 1, 'Township Committee', '2026-03-02', 6, NULL),
		(2, 'example-city:city-council:2026-04-01', 2, 'City Council', '2026-04-01', 1, NULL)`,

	`INSERT INTO documents (id, sha256, ext, bytes, government_id, body, kind_id, meeting_date, title,
		source_url, fetched_at, page_count, text_source_id, posted_at, meeting_id, parent_kind_id) VALUES
		(1, 'SHA_AA', 'pdf', 1000, 1, 'Township Committee', 2, '2026-03-02', 'Minutes | March 2',
		 'https://example.org/minutes-0302.pdf', '2026-03-10T00:00:00Z', 2, 1, '2026-03-05T09:00:00', 1, -1),
		(2, 'SHA_BB', 'pdf', 2000, 2, 'City Council', 1, '2026-04-01', 'Agenda April 1',
		 'https://example.org/agenda-0401.pdf', '2026-04-02T00:00:00Z', 1, 1, NULL, 2, -1),
		(3, 'SHA_CC', 'pdf', 3000, 1, 'Township Committee', 1, '2026-02-02', 'Agenda February 2',
		 'https://example.org/agenda-0202.pdf', '2026-02-03T00:00:00Z', 1, 1, '2026-01-30T12:00:00', NULL, -1)`,

	`INSERT INTO pages (id, document_id, page_no, page_text, text_source_id) VALUES
		(1, 1, 1, 'The committee discussed the bike lane on Main Street.', 1),
		(2, 1, 2, 'Resolution adopted by roll call.', 1),
		(3, 2, 1, 'Agenda item: bike lane ordinance, first reading.', 1),
		(4, 3, 1, 'Agenda item: budget introduction.', 1)`,

	`INSERT INTO pages_fts (pages_fts) VALUES ('rebuild')`,

	`INSERT INTO chunk_sets (id, name, target_chars, overlap_chars, header, split, chunker_version) VALUES
		(1, 'nomic-1200', 1200, 200, 'none', 'space', 1)`,

	`INSERT INTO embedding_runs (id, model, chunk_set_id, dimensions, doc_prefix, query_prefix) VALUES
		(1, 'test-embed', 1, 3, 'search_document: ', 'search_query: ')`,

	`INSERT INTO chunks (id, chunk_set_id, chunk_key, document_id, chunk_no, page_start, page_end,
		char_start, char_end, chunk_text) VALUES
		(1, 1, 'SHA_AA:0000', 1, 0, 1, 1, 0, 56, 'The committee discussed the bike lane on Main Street.'),
		(2, 1, 'SHA_AA:0001', 1, 1, 2, 2, 57, 90, 'Resolution adopted by roll call.'),
		(3, 1, 'SHA_BB:0000', 2, 0, 1, 1, 0, 45, 'Agenda item: bike lane ordinance, first reading.')`,

	`INSERT INTO chunks_fts (chunks_fts) VALUES ('rebuild')`,
}

// Vec0Slot is one slot of a sqlite-vec block: a chunk id and its vector, or an unused slot (a
// deleted vector), which keeps its bytes but has its validity bit clear.
type Vec0Slot struct {
	ChunkID int64
	Vector  []float32
	Unused  bool
}

// AddVec0 writes the storage tables sqlite-vec v<major>.<minor> keeps for chunk_vectors_<runID>, the
// way builddb's sqlite-vec index stores them (see internal/search/vec0.go): blocks of blockSize
// slots, a validity bitmap (least significant bit first), each slot's chunk id as a little-endian
// int64, and the vectors as little-endian float32. Slots past the last one are unused, with chunk
// id 0 and a zero vector. The vec0 virtual table itself is not created: ucr reads only these.
func AddVec0(t testing.TB, path string, runID int64, major, minor, blockSize int, slots []Vec0Slot) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	name := fmt.Sprintf("chunk_vectors_%d", runID)
	dims := len(slots[0].Vector)
	stmts := []string{
		`CREATE TABLE "` + name + `_info" (key text primary key, value any)`,
		`CREATE TABLE "` + name + `_chunks"(chunk_id INTEGER PRIMARY KEY AUTOINCREMENT,size INTEGER NOT NULL,validity BLOB NOT NULL,rowids BLOB NOT NULL)`,
		`CREATE TABLE "` + name + `_rowids"(rowid INTEGER PRIMARY KEY AUTOINCREMENT,id,chunk_id INTEGER,chunk_offset INTEGER)`,
		`CREATE TABLE "` + name + `_vector_chunks00"(rowid PRIMARY KEY,vectors BLOB NOT NULL)`,
		fmt.Sprintf(`INSERT INTO "`+name+`_info" VALUES ('CREATE_VERSION', 'v%d.%d.0'),
			('CREATE_VERSION_MAJOR', %d), ('CREATE_VERSION_MINOR', %d), ('CREATE_VERSION_PATCH', 0)`,
			major, minor, major, minor),
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("add vec0: %v", err)
		}
	}
	for block := 0; block*blockSize < len(slots); block++ {
		validity := make([]byte, (blockSize+7)/8)
		rowids := make([]byte, blockSize*8)
		vectors := make([]byte, blockSize*dims*4)
		for i := 0; i < blockSize; i++ {
			n := block*blockSize + i
			if n >= len(slots) {
				break
			}
			s := slots[n]
			if !s.Unused {
				validity[i/8] |= 1 << (i % 8)
			}
			binary.LittleEndian.PutUint64(rowids[i*8:], uint64(s.ChunkID))
			copy(vectors[i*dims*4:], blob(s.Vector))
			if !s.Unused {
				if _, err := db.Exec(`INSERT INTO "`+name+`_rowids" (rowid, chunk_id, chunk_offset) VALUES (?, ?, ?)`,
					s.ChunkID, block+1, i); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := db.Exec(`INSERT INTO "`+name+`_chunks" (chunk_id, size, validity, rowids) VALUES (?, ?, ?, ?)`,
			block+1, blockSize, validity, rowids); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO "`+name+`_vector_chunks00" (rowid, vectors) VALUES (?, ?)`,
			block+1, vectors); err != nil {
			t.Fatal(err)
		}
	}
}
