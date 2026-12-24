package search

import (
	"database/sql"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"
)

// TestBlocksOfARealBuild reads a database built by the pipeline. It runs only when UCR_REAL_DB
// names one, for example:
//
//	UCR_REAL_DB=../union-county-records/data/ucrecords.sqlite go test ./internal/search -run RealBuild -v
//
// For each run it checks that there is one vector per chunk of the run's chunk set, and that a
// stored vector, used as the query, ranks its own chunk first.
func TestBlocksOfARealBuild(t *testing.T) {
	path := os.Getenv("UCR_REAL_DB")
	if path == "" {
		t.Skip("UCR_REAL_DB is not set")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT model FROM embedding_runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var models []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		models = append(models, m)
	}
	rows.Close()
	for _, model := range models {
		run, _, err := runForModel(db, model)
		if err != nil {
			t.Fatal(err)
		}
		var chunks, vectors int
		if err := db.QueryRow(`SELECT COUNT(*) FROM chunks WHERE chunk_set_id = (SELECT chunk_set_id FROM embedding_runs WHERE id = ?)`, run.id).Scan(&chunks); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT COALESCE(SUM(vectors), 0) FROM chunk_vector_blocks WHERE embedding_run_id = ?`, run.id).Scan(&vectors); err != nil {
			t.Fatal(err)
		}
		if vectors == 0 {
			t.Logf("%s: no vectors in this build", model)
			continue
		}
		if vectors != chunks {
			t.Errorf("%s: %d vectors for %d chunks", model, vectors, chunks)
		}

		// The first vector of the middle block, scaled back to floats, is the query.
		var ids, values []byte
		var scales []byte
		if err := db.QueryRow(`SELECT chunk_ids, scales, embeddings FROM chunk_vector_blocks
			WHERE embedding_run_id = ? ORDER BY block_no LIMIT 1 OFFSET (SELECT COUNT(*) / 2 FROM chunk_vector_blocks WHERE embedding_run_id = ?)`,
			run.id, run.id).Scan(&ids, &scales, &values); err != nil {
			t.Fatal(err)
		}
		want := int64(binary.LittleEndian.Uint64(ids))
		scale := float64(math.Float32frombits(binary.LittleEndian.Uint32(scales)))
		query := make([]float64, run.dims)
		for j := range query {
			query[j] = float64(int8(values[j])) * scale
		}
		start := time.Now()
		all, err := blockScores(db, run, query, nil)
		if err != nil {
			t.Fatal(err)
		}
		top := topIDs(all, 10)
		t.Logf("%s: %d vectors, %d dimensions, scored in %v", model, len(all), run.dims, time.Since(start))
		if top[0] != want {
			// Another chunk may hold the same text, and so the same vector; check the score.
			var best float64
			for _, s := range all {
				if s.id == top[0] {
					best = s.score
				}
			}
			if best < 0.9999 {
				t.Errorf("%s: chunk %d ranks %v first (score %v)", model, want, top[0], best)
			}
		}
	}
}
