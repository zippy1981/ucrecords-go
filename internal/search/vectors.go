package search

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
)

// The vectors are stored in chunk_vector_blocks (schema 4; union-county-records
// docs/adr/0006-int8-vector-blocks.md): up to 1,024 vectors of one embedding run per row. A row
// holds the chunk ids (little-endian int64), one scale per vector (little-endian float32) and the
// int8 values, vector after vector. value = int8 * scale. Cosine similarity does not depend on the
// scale, so the ranking uses the int8 values alone.

// vectorRun is the embedding run a search ranks with.
type vectorRun struct {
	id   int64
	dims int
}

// scored is one chunk's similarity with the query.
type scored struct {
	id    int64
	score float64
}

// runForModel returns the run that embedded the model. ok is false when the database has none.
func runForModel(db *sql.DB, model string) (run vectorRun, ok bool, err error) {
	err = db.QueryRow(`SELECT id, dimensions FROM embedding_runs WHERE model = ?`, model).Scan(&run.id, &run.dims)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return vectorRun{}, false, nil
	case err != nil:
		return vectorRun{}, false, fmt.Errorf("embedding run: %w", err)
	}
	return run, true, nil
}

// allowedChunks returns the ids of the run's chunks that pass the filters.
func allowedChunks(db *sql.DB, run vectorRun, f Filters) (map[int64]struct{}, error) {
	where, params := f.clause()
	args := append([]any{run.id}, params...)
	rows, err := db.Query(
		`SELECT c.id FROM chunks c
		 JOIN document_info d ON d.id = c.document_id
		 WHERE c.chunk_set_id = (SELECT chunk_set_id FROM embedding_runs WHERE id = ?) AND `+where,
		args...)
	if err != nil {
		return nil, fmt.Errorf("vector search filters: %w", err)
	}
	defer rows.Close()
	ids, err := scanIDs(rows)
	if err != nil {
		return nil, err
	}
	allowed := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		allowed[id] = struct{}{}
	}
	return allowed, nil
}

// blockScores scores every vector of the run against the query. When allowed is not nil, only
// the chunks in it are scored.
func blockScores(db *sql.DB, run vectorRun, query []float64, allowed map[int64]struct{}) ([]scored, error) {
	if len(query) != run.dims {
		return nil, fmt.Errorf("query has %d dimensions, stored vectors have %d", len(query), run.dims)
	}
	var qnorm float64
	for _, x := range query {
		qnorm += x * x
	}
	qnorm = math.Sqrt(qnorm)

	rows, err := db.Query(
		`SELECT block_no, vectors, chunk_ids, embeddings FROM chunk_vector_blocks
		 WHERE embedding_run_id = ?`, run.id)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer rows.Close()

	var out []scored
	for rows.Next() {
		var blockNo, count int64
		var ids, values []byte
		if err := rows.Scan(&blockNo, &count, &ids, &values); err != nil {
			return nil, err
		}
		if count < 0 || int64(len(ids)) != 8*count || int64(len(values)) != count*int64(run.dims) {
			return nil, fmt.Errorf("run %d block %d: %d bytes of ids and %d bytes of values for %d vectors of %d dimensions",
				run.id, blockNo, len(ids), len(values), count, run.dims)
		}
		for i := range int(count) {
			id := int64(binary.LittleEndian.Uint64(ids[i*8:]))
			if allowed != nil {
				if _, ok := allowed[id]; !ok {
					continue
				}
			}
			out = append(out, scored{id, int8Cosine(query, qnorm, values[i*run.dims:(i+1)*run.dims])})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// int8Cosine is the cosine similarity of the query (whose norm is qnorm) and one stored vector.
// A zero vector scores 0.
func int8Cosine(query []float64, qnorm float64, v []byte) float64 {
	var dot float64
	var vv int64
	for j, b := range v {
		x := int64(int8(b))
		dot += query[j] * float64(x)
		vv += x * x
	}
	if qnorm == 0 || vv == 0 {
		return 0
	}
	return dot / (qnorm * math.Sqrt(float64(vv)))
}

// topIDs returns the ids of the best n scores, best first. Ties go to the larger id, as the
// Python tuple sort did.
func topIDs(all []scored, n int) []int64 {
	sort.Slice(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].id > all[j].id
	})
	if len(all) > n {
		all = all[:n]
	}
	ids := make([]int64, len(all))
	for i, s := range all {
		ids[i] = s.id
	}
	return ids
}
