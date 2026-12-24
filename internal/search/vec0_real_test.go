package search

import (
	"database/sql"
	"os"
	"testing"
)

// TestVec0MatchesChunkEmbeddingsOnARealBuild compares the two vector paths on a real build. It is
// skipped unless UCR_REAL_DB names one (a published ucrecords.sqlite). Each stored vector of a few
// chunks is used as the query, so no Ollama server is needed.
func TestVec0MatchesChunkEmbeddingsOnARealBuild(t *testing.T) {
	path := os.Getenv("UCR_REAL_DB")
	if path == "" {
		t.Skip("UCR_REAL_DB is not set")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	models, err := db.Query(`SELECT model FROM embedding_runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for models.Next() {
		var m string
		models.Scan(&m)
		names = append(names, m)
	}
	models.Close()
	filters := []Filters{{}, {Governments: []string{"cranford"}}, {Kinds: []string{"minutes"}, Since: "2025-01-01"}}
	for _, model := range names {
		source, _, _, err := vectorSource(db, model)
		if err != nil || source != "vec0" {
			t.Fatalf("%s: source %q, %v; want vec0", model, source, err)
		}
		rows, _ := db.Query(`SELECT e.embedding FROM chunk_embeddings e JOIN embedding_runs r ON r.id = e.embedding_run_id
			WHERE r.model = ? ORDER BY e.chunk_id LIMIT 3 OFFSET 1000`, model)
		var queries [][]float64
		for rows.Next() {
			var b []byte
			rows.Scan(&b)
			v, _ := fromBlob(b)
			queries = append(queries, v)
		}
		rows.Close()
		for qi, q := range queries {
			for _, f := range filters {
				want := rank(t, func() ([]scored, error) { return embeddingScores(db, q, model, f) })
				got := rank(t, func() ([]scored, error) { return vectorScores(db, q, model, f) })
				if len(got) == 0 || len(got) != len(want) {
					t.Fatalf("%s query %d %+v: %d vs %d candidates", model, qi, f, len(got), len(want))
				}
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("%s query %d %+v: rank %d is %d, want %d", model, qi, f, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func rank(t *testing.T, scores func() ([]scored, error)) []int64 {
	t.Helper()
	all, err := scores()
	if err != nil {
		t.Fatal(err)
	}
	return topIDs(all)
}
