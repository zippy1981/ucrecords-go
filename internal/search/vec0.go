package search

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
)

// The pipeline (union-county-records, builddb) also writes each embedding run's vectors to a
// sqlite-vec index, chunk_vectors_<run id>. ucr cannot load the sqlite-vec extension: it is built
// without cgo, because a cgo build reserves more address space than the website host's 1 GiB CGI
// limit allows (ucrecords-go#39). So ucr reads the index's storage tables, which are plain SQLite
// tables, directly.
//
// sqlite-vec's vec0 index is a flat index: a search inside SQLite also compares every vector. The
// gain is the layout: vectors stored 1,024 to a blob, so the scan reads about 180 rows instead of
// one row per chunk, about three times faster on the 2026-12-24 build.
//
// The layout, as sqlite-vec v0.1.x writes it, for a vec0 table T with one vector column:
//
//	T_info(key, value)                       CREATE_VERSION_MAJOR 0, CREATE_VERSION_MINOR 1
//	T_chunks(chunk_id, size, validity, rowids)
//	    size      slots in the block (1,024)
//	    validity  one bit per slot, least significant bit first; 1 when the slot holds a vector
//	    rowids    one little-endian int64 per slot: the vector's rowid, here the chunk's id
//	T_vector_chunks00(rowid, vectors)        rowid = T_chunks.chunk_id; size slots of
//	                                         little-endian float32, dimensions each
//
// Any other version, or a missing table, falls back to chunk_embeddings, which every build has.

// vec0Table is the name of an embedding run's sqlite-vec index.
func vec0Table(runID int64) string { return fmt.Sprintf("chunk_vectors_%d", runID) }

// vec0Usable reports whether the run's sqlite-vec storage is present and in a layout ucr reads.
func vec0Usable(db *sql.DB, runID int64) (bool, error) {
	t := vec0Table(runID)
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN (?, ?, ?)`,
		t+"_info", t+"_chunks", t+"_vector_chunks00").Scan(&n)
	if err != nil {
		return false, fmt.Errorf("vector index: %w", err)
	}
	if n != 3 {
		return false, nil
	}
	var major, minor sql.NullInt64
	err = db.QueryRow(`SELECT
		(SELECT value FROM "`+t+`_info" WHERE key = 'CREATE_VERSION_MAJOR'),
		(SELECT value FROM "`+t+`_info" WHERE key = 'CREATE_VERSION_MINOR')`).Scan(&major, &minor)
	if err != nil {
		return false, fmt.Errorf("vector index %s: %w", t, err)
	}
	return major.Valid && minor.Valid && major.Int64 == 0 && minor.Int64 == 1, nil
}

// vec0Block is one block's slot count, in-use bitmap and chunk ids, from T_chunks.
type vec0Block struct {
	size     int64
	validity []byte
	rowids   []byte
}

// vec0Scores scores every vector in the run's sqlite-vec storage. It is used only for a search
// with no filters: every chunk of the run is a candidate, as in the chunk_embeddings scan. The
// score is the same float64 cosine, computed in the same order, so the ranking is the same.
//
// The block descriptions are read first (a few KB each), then the vector blobs in table order:
// joining the two tables, or ordering the blobs, makes SQLite copy every blob into a temporary
// B-tree first, which takes longer than the scan it is meant to speed up.
func vec0Scores(db *sql.DB, runID int64, query []float64) ([]scored, error) {
	t := vec0Table(runID)
	blocks, err := vec0Blocks(db, t)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT rowid, vectors FROM "` + t + `_vector_chunks00"`)
	if err != nil {
		return nil, fmt.Errorf("vector index %s: %w", t, err)
	}
	defer rows.Close()

	dims := len(query)
	width := int64(dims) * 4
	var na float64
	for _, q := range query {
		na += q * q
	}
	sqrtNA := math.Sqrt(na)
	var out []scored
	for rows.Next() {
		var block int64
		var vectors []byte
		if err := rows.Scan(&block, &vectors); err != nil {
			return nil, err
		}
		b, ok := blocks[block]
		if !ok {
			return nil, fmt.Errorf("vector index %s: vectors for block %d, which %s_chunks does not list", t, block, t)
		}
		if int64(len(vectors)) != b.size*width {
			return nil, fmt.Errorf("vector index %s block %d: %d bytes of vectors for %d slots of %d dimensions",
				t, block, len(vectors), b.size, dims)
		}
		for slot := int64(0); slot < b.size; slot++ {
			if b.validity[slot/8]&(1<<(slot%8)) == 0 {
				continue
			}
			id := int64(binary.LittleEndian.Uint64(b.rowids[slot*8:]))
			raw := vectors[slot*width : (slot+1)*width]
			var dot, nb float64
			for i, q := range query {
				v := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:])))
				dot += q * v
				nb += v * v
			}
			score := 0.0
			if na != 0 && nb != 0 {
				score = dot / (sqrtNA * math.Sqrt(nb))
			}
			out = append(out, scored{id, score})
		}
	}
	return out, rows.Err()
}

// vec0Blocks reads T_chunks: each block's slot count, bitmap and chunk ids, checked for size.
func vec0Blocks(db *sql.DB, t string) (map[int64]vec0Block, error) {
	rows, err := db.Query(`SELECT chunk_id, size, validity, rowids FROM "` + t + `_chunks"`)
	if err != nil {
		return nil, fmt.Errorf("vector index %s: %w", t, err)
	}
	defer rows.Close()
	out := map[int64]vec0Block{}
	for rows.Next() {
		var id int64
		var b vec0Block
		if err := rows.Scan(&id, &b.size, &b.validity, &b.rowids); err != nil {
			return nil, err
		}
		switch {
		case b.size < 0 || int64(len(b.validity))*8 < b.size:
			return nil, fmt.Errorf("vector index %s block %d: validity has %d bytes for %d slots", t, id, len(b.validity), b.size)
		case int64(len(b.rowids)) != b.size*8:
			return nil, fmt.Errorf("vector index %s block %d: rowids has %d bytes for %d slots", t, id, len(b.rowids), b.size)
		}
		out[id] = b
	}
	return out, rows.Err()
}
