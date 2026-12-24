package search

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// The fixture's chunk_embeddings for storetest.Model (run 1): chunk 1 {1,0,0}, 2 {0,1,0}, 3 {0.9,0.1,0}.

// sameVectors is the fixture's vectors as sqlite-vec slots, with an unused slot between them.
var sameVectors = []storetest.Vec0Slot{
	{ChunkID: 1, Vector: []float32{1, 0, 0}},
	{ChunkID: 99, Vector: []float32{1, 0, 0}, Unused: true}, // deleted: must never be scored
	{ChunkID: 2, Vector: []float32{0, 1, 0}},
	{ChunkID: 3, Vector: []float32{0.9, 0.1, 0}},
}

func openPath(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func withVec0(t *testing.T, major, minor, blockSize int, slots []storetest.Vec0Slot) *sql.DB {
	t.Helper()
	path := storetest.New(t)
	storetest.AddVec0(t, path, 1, major, minor, blockSize, slots)
	return openPath(t, path)
}

func source(t *testing.T, db *sql.DB, model string) string {
	t.Helper()
	s, _, _, err := vectorSource(db, model)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTheVectorIndexIsReadWhenItIsPresent(t *testing.T) {
	db := withVec0(t, 0, 1, 2, sameVectors) // blocks of 2 slots: 2 blocks, the second full
	if got := source(t, db, storetest.Model); got != "vec0" {
		t.Fatalf("source = %q, want vec0", got)
	}
	_, runID, dims, _ := vectorSource(db, storetest.Model)
	if runID != 1 || dims != 3 {
		t.Errorf("run %d, %d dimensions; want run 1, 3 dimensions", runID, dims)
	}
}

func TestBothPathsGiveTheSameScoresAndRanking(t *testing.T) {
	for _, blockSize := range []int{1, 3, 1024} { // one slot a block; a partial last block; one block
		db := withVec0(t, 0, 1, blockSize, sameVectors)
		for _, q := range [][]float64{{1, 0, 0}, {0.2, 0.7, 0.1}, {0, 0, 1}} {
			fromIndex, err := vec0Scores(db, 1, q)
			if err != nil {
				t.Fatal(err)
			}
			fromRows, err := embeddingScores(db, q, storetest.Model, Filters{})
			if err != nil {
				t.Fatal(err)
			}
			want := map[int64]float64{}
			for _, s := range fromRows {
				want[s.id] = s.score
			}
			if len(fromIndex) != len(want) {
				t.Fatalf("block %d query %v: %d scores from the index, %d from chunk_embeddings", blockSize, q, len(fromIndex), len(want))
			}
			for _, s := range fromIndex {
				if w, ok := want[s.id]; !ok || w != s.score {
					t.Errorf("block %d query %v: chunk %d score %v, want exactly %v", blockSize, q, s.id, s.score, w)
				}
			}
			a, b := topIDs(fromIndex), topIDs(fromRows)
			if len(a) != len(b) {
				t.Fatal("rankings differ in length")
			}
			for i := range a {
				if a[i] != b[i] {
					t.Errorf("block %d query %v: rank %d is chunk %d, want %d", blockSize, q, i, a[i], b[i])
				}
			}
		}
	}
}

func TestAnUnusedSlotIsNeverScored(t *testing.T) {
	db := withVec0(t, 0, 1, 2, sameVectors)
	scores, err := vec0Scores(db, 1, []float64{1, 0, 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scores {
		if s.id == 99 {
			t.Fatalf("the unused slot (chunk 99) was scored: %v", scores)
		}
	}
	if len(scores) != 3 {
		t.Errorf("scored %d chunks, want 3", len(scores))
	}
}

// The index holds different vectors from chunk_embeddings here, so the results show which one
// a search read.
var swapped = []storetest.Vec0Slot{
	{ChunkID: 1, Vector: []float32{0, 1, 0}},
	{ChunkID: 2, Vector: []float32{0, 0, 1}},
	{ChunkID: 3, Vector: []float32{1, 0, 0}},
}

func TestAnUnfilteredSearchRanksByTheIndex(t *testing.T) {
	db := withVec0(t, 0, 1, 2, swapped)
	hits, err := Passages(db, "anything", Options{Mode: ModeVector, QueryVec: []float64{1, 0, 0}, Model: storetest.Model, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	// In the index chunk 3 is the query's vector; in chunk_embeddings it would be chunk 1.
	if len(hits) == 0 || hits[0].ChunkID != 3 {
		t.Fatalf("first hit = %+v, want chunk 3 (read from the index)", hits)
	}
}

func TestAFilteredSearchReadsChunkEmbeddings(t *testing.T) {
	db := withVec0(t, 0, 1, 2, swapped)
	hits, err := Passages(db, "anything", Options{
		Mode: ModeVector, QueryVec: []float64{1, 0, 0}, Model: storetest.Model, Limit: 3,
		Filters: Filters{Governments: []string{"example-town"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// chunk_embeddings has chunk 1 = {1,0,0}: a filtered search must rank it first.
	if len(hits) == 0 || hits[0].ChunkID != 1 {
		t.Fatalf("first hit = %+v, want chunk 1 (read from chunk_embeddings)", hits)
	}
}

func TestChunkEmbeddingsIsReadWithoutAUsableIndex(t *testing.T) {
	if got := source(t, openPath(t, storetest.New(t)), storetest.Model); got != "chunk_embeddings" {
		t.Errorf("no index: source = %q, want chunk_embeddings", got)
	}
	for _, v := range [][2]int{{0, 2}, {1, 1}, {0, 0}} {
		db := withVec0(t, v[0], v[1], 2, sameVectors)
		if got := source(t, db, storetest.Model); got != "chunk_embeddings" {
			t.Errorf("sqlite-vec v%d.%d: source = %q, want chunk_embeddings", v[0], v[1], got)
		}
	}
	db := withVec0(t, 0, 1, 2, sameVectors)
	if got := source(t, db, "no-such-model"); got != "chunk_embeddings" {
		t.Errorf("unknown model: source = %q, want chunk_embeddings", got)
	}
	if _, err := db.Exec(`DROP TABLE chunk_vectors_1_vector_chunks00`); err != nil {
		t.Fatal(err)
	}
	if got := source(t, db, storetest.Model); got != "chunk_embeddings" {
		t.Errorf("missing vector table: source = %q, want chunk_embeddings", got)
	}
}

func TestAVersionWithoutItsNumbersIsNotUsed(t *testing.T) {
	db := withVec0(t, 0, 1, 2, sameVectors)
	if _, err := db.Exec(`DELETE FROM chunk_vectors_1_info WHERE key = 'CREATE_VERSION_MINOR'`); err != nil {
		t.Fatal(err)
	}
	if got := source(t, db, storetest.Model); got != "chunk_embeddings" {
		t.Errorf("source = %q, want chunk_embeddings", got)
	}
}

func TestADamagedIndexIsAnError(t *testing.T) {
	cases := []struct {
		name, sql, want string
	}{
		{"short vectors", `UPDATE chunk_vectors_1_vector_chunks00 SET vectors = x'00' WHERE rowid = 1`, "bytes of vectors"},
		{"short validity", `UPDATE chunk_vectors_1_chunks SET validity = x'' WHERE chunk_id = 1`, "validity has 0 bytes"},
		{"short rowids", `UPDATE chunk_vectors_1_chunks SET rowids = x'00' WHERE chunk_id = 1`, "rowids has 1 bytes"},
		{"unlisted block", `DELETE FROM chunk_vectors_1_chunks WHERE chunk_id = 2`, "does not list"},
	}
	for _, c := range cases {
		db := withVec0(t, 0, 1, 2, sameVectors)
		if _, err := db.Exec(c.sql); err != nil {
			t.Fatal(err)
		}
		_, err := vectorRanking(db, []float64{1, 0, 0}, storetest.Model, Filters{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want one containing %q", c.name, err, c.want)
		}
	}
}

func TestTheIndexChecksTheQueryDimensions(t *testing.T) {
	db := withVec0(t, 0, 1, 2, sameVectors)
	_, err := Passages(db, "x", Options{Mode: ModeVector, QueryVec: []float64{1, 0}, Model: storetest.Model})
	if err == nil || !strings.Contains(err.Error(), "query has 2 dimensions, stored vectors have 3") {
		t.Fatalf("error = %v, want a dimensions error", err)
	}
}

func TestAZeroQueryScoresZeroOnBothPaths(t *testing.T) {
	db := withVec0(t, 0, 1, 2, sameVectors)
	scores, err := vec0Scores(db, 1, []float64{0, 0, 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scores {
		if s.score != 0 {
			t.Errorf("chunk %d score %v, want 0", s.id, s.score)
		}
		if c := cosine([]float64{0, 0, 0}, []float64{1, 0, 0}); c != 0 {
			t.Errorf("cosine of a zero vector = %v", c)
		}
	}
}
