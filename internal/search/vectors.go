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

// allowedChunks returns the ids of the chunks that pass the filters, in every chunk set. The
// blocks of a run hold only its own set's chunks, so the other sets' ids never match; leaving the
// set out lets SQLite start from the matching documents and read the chunk ids from the
// chunks_document index without reading a chunk row (0.04 s for one town, against 0.2 s).
func allowedChunks(db *sql.DB, f Filters) (map[int64]struct{}, error) {
	where, params := f.clause()
	rows, err := db.Query(
		`SELECT c.id FROM document_info d
		 CROSS JOIN chunks c ON c.document_id = d.id
		 WHERE `+where,
		params...)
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
	q32 := make([]float32, len(query))
	for j, x := range query {
		qnorm += x * x
		q32[j] = float32(x)
	}
	qnorm = math.Sqrt(qnorm)

	rows, err := db.Query(
		`SELECT block_no, vectors, chunk_ids, embeddings FROM chunk_vector_blocks
		 WHERE embedding_run_id = ?`, run.id)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer rows.Close()

	out := make([]scored, 0, 1024)
	for rows.Next() {
		var blockNo, count int64
		var ids, values sql.RawBytes // valid until the next row; read in place, not copied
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
			out = append(out, scored{id, int8Cosine(q32, qnorm, values[i*run.dims:(i+1)*run.dims])})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// int8Cosine is the cosine similarity of the query (whose norm is qnorm) and one stored vector.
// A zero vector scores 0. The query is float32: the stored values carry 8 bits, so float32 sums
// lose nothing that matters to the ranking. Four running sums let the CPU overlap the additions.
func int8Cosine(query []float32, qnorm float64, v []byte) float64 {
	v = v[:len(query)]
	var d0, d1, d2, d3 float32
	var n0, n1, n2, n3 int32
	j := 0
	for ; j+4 <= len(v); j += 4 {
		x0, x1, x2, x3 := int32(int8(v[j])), int32(int8(v[j+1])), int32(int8(v[j+2])), int32(int8(v[j+3]))
		d0 += query[j] * float32(x0)
		d1 += query[j+1] * float32(x1)
		d2 += query[j+2] * float32(x2)
		d3 += query[j+3] * float32(x3)
		n0 += x0 * x0
		n1 += x1 * x1
		n2 += x2 * x2
		n3 += x3 * x3
	}
	for ; j < len(v); j++ {
		x := int32(int8(v[j]))
		d0 += query[j] * float32(x)
		n0 += x * x
	}
	vv := int64(n0) + int64(n1) + int64(n2) + int64(n3)
	if qnorm == 0 || vv == 0 {
		return 0
	}
	return float64(d0+d1+d2+d3) / (qnorm * math.Sqrt(float64(vv)))
}

// better reports whether a ranks before b: the higher score, and on a tie the larger id, as the
// Python tuple sort did.
func better(a, b scored) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	return a.id > b.id
}

// topIDs returns the ids of the best n scores, best first. It keeps the best n seen so far in a
// heap whose root is the worst of them, so it never sorts the whole list.
func topIDs(all []scored, n int) []int64 {
	if n <= 0 {
		return []int64{}
	}
	h := make([]scored, 0, min(n, len(all)))
	down := func(i int) {
		for {
			worst, l, r := i, 2*i+1, 2*i+2
			if l < len(h) && better(h[worst], h[l]) {
				worst = l
			}
			if r < len(h) && better(h[worst], h[r]) {
				worst = r
			}
			if worst == i {
				return
			}
			h[i], h[worst] = h[worst], h[i]
			i = worst
		}
	}
	for _, s := range all {
		switch {
		case len(h) < n:
			h = append(h, s)
			for i := len(h) - 1; i > 0; {
				p := (i - 1) / 2
				if !better(h[p], h[i]) {
					break
				}
				h[i], h[p] = h[p], h[i]
				i = p
			}
		case better(s, h[0]):
			h[0] = s
			down(0)
		}
	}
	sort.Slice(h, func(i, j int) bool { return better(h[i], h[j]) })
	ids := make([]int64, len(h))
	for i, s := range h {
		ids[i] = s.id
	}
	return ids
}
