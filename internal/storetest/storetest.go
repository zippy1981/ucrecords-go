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
	SchemaMajor = 4
	SchemaMinor = 0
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
	AddBlock(t, db, 2, 0, []int64{4}, [][]float32{{0.9, 0.1, 0}})
}

// Block is one chunk_vector_blocks row, encoded the way the pipeline writes it
// (union-county-records src/ucrecords/vectors.py).
type Block struct {
	ChunkIDs   []byte // little-endian int64 per vector
	Scales     []byte // little-endian float32 per vector
	Embeddings []byte // int8 values, vector after vector
}

// EncodeBlock quantizes the vectors as the pipeline does: scale = largest absolute value / 127,
// value = round(v / scale) to the nearest even, between -127 and 127. A zero vector has scale 0.
func EncodeBlock(ids []int64, vecs [][]float32) Block {
	var b Block
	for i, v := range vecs {
		b.ChunkIDs = binary.LittleEndian.AppendUint64(b.ChunkIDs, uint64(ids[i]))
		var top float32
		for _, x := range v {
			top = max(top, float32(math.Abs(float64(x))))
		}
		scale := top / 127
		b.Scales = binary.LittleEndian.AppendUint32(b.Scales, math.Float32bits(scale))
		for _, x := range v {
			q := 0.0
			if scale != 0 {
				q = math.Max(-127, math.Min(127, math.RoundToEven(float64(x/scale))))
			}
			b.Embeddings = append(b.Embeddings, byte(int8(q)))
		}
	}
	return b
}

// AddBlock writes one block of vectors for the run.
func AddBlock(t testing.TB, db *sql.DB, runID, blockNo int64, ids []int64, vecs [][]float32) {
	t.Helper()
	b := EncodeBlock(ids, vecs)
	if _, err := db.Exec(
		`INSERT INTO chunk_vector_blocks (embedding_run_id, block_no, vectors, chunk_ids, scales, embeddings)
		 VALUES (?, ?, ?, ?, ?, ?)`, runID, blockNo, len(ids), b.ChunkIDs, b.Scales, b.Embeddings,
	); err != nil {
		t.Fatalf("add vector block: %v", err)
	}
}

// RenameModel gives the fixture's embedding run (Model) another model name and dims dimensions. Each
// vector keeps its first numbers and is padded with zeros (the scales are unchanged), so every cosine
// stays the same.
func RenameModel(t testing.TB, path, model string, dims int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`UPDATE embedding_runs SET model = ?, dimensions = ? WHERE id = 1`, model, dims); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT id, vectors, embeddings FROM chunk_vector_blocks WHERE embedding_run_id = 1`)
	if err != nil {
		t.Fatal(err)
	}
	padded := map[int64][]byte{}
	for rows.Next() {
		var id, count int64
		var raw []byte
		if err := rows.Scan(&id, &count, &raw); err != nil {
			t.Fatal(err)
		}
		old := len(raw) / int(count)
		out := make([]byte, 0, int(count)*dims)
		for i := range int(count) {
			out = append(out, raw[i*old:(i+1)*old]...)
			out = append(out, make([]byte, dims-old)...)
		}
		padded[id] = out
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for id, raw := range padded {
		if _, err := db.Exec(`UPDATE chunk_vector_blocks SET embeddings = ? WHERE id = ?`, raw, id); err != nil {
			t.Fatal(err)
		}
	}
}

// AddDocuments adds n documents that each match "library" on three pages and in three chunks, with
// a vector for each chunk close to {0, 0, 1}. Searches return one passage of each.
func AddDocuments(t testing.TB, path string, n int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin() // one transaction: a commit for each row is slow
	if err != nil {
		t.Fatal(err)
	}
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var ids []int64
	var vecs [][]float32
	for doc := 1000; doc < 1000+n; doc++ {
		sha := fmt.Sprintf("%064d", doc)
		exec(`INSERT INTO documents (id, sha256, ext, bytes, government_id, body, kind_id, meeting_date, title,
			source_url, fetched_at, page_count, text_source_id, parent_kind_id)
			VALUES (?, ?, 'pdf', 1, 1, 'Library Board', 2, '2026-01-05', 'Minutes', ?, '2026-01-06T00:00:00Z', 3, 1, -1)`,
			doc, sha, fmt.Sprintf("https://example.org/library-%d.pdf", doc))
		for part := 0; part < 3; part++ {
			id := int64(doc*10 + part)
			text := fmt.Sprintf("The library board met, part %d.", part)
			exec(`INSERT INTO pages (id, document_id, page_no, page_text, text_source_id) VALUES (?, ?, ?, ?, 1)`,
				id, doc, part+1, text)
			exec(`INSERT INTO chunks (id, chunk_set_id, chunk_key, document_id, chunk_no, page_start, page_end,
				char_start, char_end, chunk_text) VALUES (?, 1, ?, ?, ?, ?, ?, 0, ?, ?)`,
				id, fmt.Sprintf("%s:%04d", sha, part), doc, part, part+1, part+1, len(text), text)
			ids = append(ids, id)
			vecs = append(vecs, []float32{0, float32(part) / 100, 1})
		}
	}
	exec(`INSERT INTO pages_fts (pages_fts) VALUES ('rebuild')`)
	exec(`INSERT INTO chunks_fts (chunks_fts) VALUES ('rebuild')`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	AddBlock(t, db, 1, 1, ids, vecs)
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
	// One block of Model's vectors, one per chunk, in chunk-id order.
	AddBlock(t, db, 1, 0, []int64{1, 2, 3}, [][]float32{
		{1, 0, 0},     // aa11 page 1, "bike lane on Main Street"
		{0, 1, 0},     // aa11 page 2, "roll call"
		{0.9, 0.1, 0}, // bb22, "bike lane ordinance"
	})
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
