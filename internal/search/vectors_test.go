package search

import (
	"database/sql"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// The values the pipeline writes for these vectors (union-county-records tests/embed/test_vectors.py
// checks the same numbers on the Python side).
func TestEncodeBlockMatchesThePipeline(t *testing.T) {
	b := storetest.EncodeBlock([]int64{7, 9}, [][]float32{{0.5, -1, 0.25}, {2, 1, -0.5}})
	got := make([]int8, len(b.Embeddings))
	for i, v := range b.Embeddings {
		got[i] = int8(v)
	}
	if want := []int8{64, -127, 32, 127, 64, -32}; !slices.Equal(got, want) {
		t.Errorf("int8 values = %v, want %v", got, want)
	}
	if id := binary.LittleEndian.Uint64(b.ChunkIDs[8:]); id != 9 {
		t.Errorf("second chunk id = %d, want 9", id)
	}
	if s := math.Float32frombits(binary.LittleEndian.Uint32(b.Scales[4:])); s != float32(2)/127 {
		t.Errorf("second scale = %v, want 2/127", s)
	}
}

func TestInt8CosineIsTheCosineOfTheStoredValues(t *testing.T) {
	q := []float32{1, 2, 2}
	v := []byte{0xfd, 0, 4} // int8 (-3, 0, 4)
	// dot = -3 + 8 = 5; |q| = 3; |v| = 5.
	if got, want := int8Cosine(q, 3, v), 5.0/15; math.Abs(got-want) > 1e-12 {
		t.Errorf("cosine = %v, want %v", got, want)
	}
}

func TestInt8CosineOfAZeroVectorOrQueryIsZero(t *testing.T) {
	if got := int8Cosine([]float32{1, 0}, 1, []byte{0, 0}); got != 0 {
		t.Errorf("zero vector scored %v, want 0", got)
	}
	if got := int8Cosine([]float32{0, 0}, 0, []byte{1, 0}); got != 0 {
		t.Errorf("zero query scored %v, want 0", got)
	}
}

func TestBlockScoresReadsEveryBlockOfTheRun(t *testing.T) {
	db := open(t)
	// A second block for Model's run, holding chunk 4 (which is on another chunk set: the scan
	// does not join chunks, so it is scored all the same).
	storetest.AddBlock(t, db, 1, 1, []int64{4}, [][]float32{{0, 0, 1}})
	run, ok, err := runForModel(db, storetest.Model)
	if err != nil || !ok {
		t.Fatalf("runForModel: %v, %v", ok, err)
	}
	all, err := blockScores(db, run, []float64{0, 0, 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("scored %d vectors, want 4: %+v", len(all), all)
	}
	if ids := topIDs(all, 1); ids[0] != 4 {
		t.Errorf("best = %d, want chunk 4 (the same direction as the query)", ids[0])
	}
}

func TestBlockScoresSkipsChunksTheFilterLeavesOut(t *testing.T) {
	db := open(t)
	run, _, err := runForModel(db, storetest.Model)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := allowedChunks(db, Filters{Governments: []string{"example-town"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(allowed) != 2 {
		t.Fatalf("allowed = %v, want chunks 1 and 2 (example-town's document)", allowed)
	}
	all, err := blockScores(db, run, []float64{1, 0, 0}, allowed)
	if err != nil {
		t.Fatal(err)
	}
	if ids := topIDs(all, 10); !slices.Equal(ids, []int64{1, 2}) {
		t.Errorf("ranking = %v, want [1 2]: chunk 3 is example-city's", ids)
	}
}

func TestAFilteredRankingHoldsOnlyTheRunsOwnChunks(t *testing.T) {
	path := storetest.New(t)
	storetest.AddSmallSet(t, path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := Filters{Governments: []string{"example-city"}}
	// The allowed list spans every chunk set: chunk 3 (nomic-1200) and chunk 4 (minilm-256).
	allowed, err := allowedChunks(db, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(allowed) != 2 {
		t.Fatalf("allowed = %v, want chunks 3 and 4", allowed)
	}
	// Each run's ranking holds only the chunks of its own set: its blocks hold no others.
	for model, want := range map[string][]int64{storetest.Model: {3}, storetest.SmallModel: {4}} {
		ids, err := vectorRanking(db, []float64{1, 0, 0}, model, f, candidates)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s ranking = %v, want %v", model, ids, want)
		}
	}
}

func TestVectorSearchWithAFilterRanksOnlyThatGovernment(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "anything", Options{
		Mode:     ModeVector,
		QueryVec: []float64{1, 0, 0},
		Model:    storetest.Model,
		Filters:  Filters{Governments: []string{"example-city"}},
		Limit:    3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ChunkID != 3 || hits[0].Government != "example-city" {
		t.Fatalf("hits = %+v, want chunk 3 of example-city only", hits)
	}
}

func TestAModelWithNoRunHasNoVectorRanking(t *testing.T) {
	db := open(t)
	ids, err := vectorRanking(db, []float64{1, 0, 0}, "not-a-model", Filters{}, candidates)
	if err != nil || ids != nil {
		t.Errorf("ranking = %v, %v; want nil, nil", ids, err)
	}
}

func TestADamagedBlockIsAnError(t *testing.T) {
	db := open(t)
	if _, err := db.Exec(`UPDATE chunk_vector_blocks SET embeddings = x'01' WHERE embedding_run_id = 1`); err != nil {
		t.Fatal(err)
	}
	_, err := vectorRanking(db, []float64{1, 0, 0}, storetest.Model, Filters{}, candidates)
	if err == nil || !strings.Contains(err.Error(), "run 1 block 0: 24 bytes of ids and 1 bytes of values for 3 vectors of 3 dimensions") {
		t.Errorf("err = %v, want the damaged block named", err)
	}
}

func TestABlockWithANegativeCountIsAnError(t *testing.T) {
	db := open(t)
	if _, err := db.Exec(`UPDATE chunk_vector_blocks SET vectors = -1`); err != nil {
		t.Fatal(err)
	}
	if _, err := vectorRanking(db, []float64{1, 0, 0}, storetest.Model, Filters{}, candidates); err == nil {
		t.Error("a block with -1 vectors was read")
	}
}

func TestVectorRankingErrorsWhenTheTableIsMissing(t *testing.T) {
	db := open(t)
	if _, err := db.Exec(`DROP TABLE chunk_vector_blocks`); err != nil {
		t.Fatal(err)
	}
	_, err := vectorRanking(db, []float64{1, 0, 0}, storetest.Model, Filters{}, candidates)
	if err == nil || !strings.Contains(err.Error(), "vector search") {
		t.Errorf("err = %v, want a vector search error", err)
	}
}

func TestRunForModelReportsADatabaseError(t *testing.T) {
	db := open(t)
	db.Close()
	if _, _, err := runForModel(db, storetest.Model); err == nil || !strings.Contains(err.Error(), "embedding run") {
		t.Errorf("err = %v, want an embedding run error", err)
	}
}

func TestAllowedChunksReportsADatabaseError(t *testing.T) {
	db := open(t)
	db.Close()
	if _, err := allowedChunks(db, Filters{Kinds: []string{"minutes"}}); err == nil {
		t.Error("allowedChunks on a closed database returned no error")
	}
	if _, err := vectorRanking(db, []float64{1, 0, 0}, storetest.Model, Filters{Kinds: []string{"minutes"}}, candidates); err == nil {
		t.Error("vectorRanking on a closed database returned no error")
	}
}

func TestTopIDsBreaksTiesByTheLargerIDAndKeepsN(t *testing.T) {
	all := []scored{{1, 0.5}, {2, 0.9}, {3, 0.5}, {4, 0.1}}
	if got := topIDs(all, 3); !slices.Equal(got, []int64{2, 3, 1}) {
		t.Errorf("topIDs = %v, want [2 3 1]", got)
	}
}

func TestTopIDsMatchesAFullSort(t *testing.T) {
	// Many ties and more scores than n, in an order that is not sorted.
	var all []scored
	for i := range 500 {
		all = append(all, scored{int64(i), float64((i * 37) % 11)})
	}
	want := slices.Clone(all)
	slices.SortFunc(want, func(a, b scored) int {
		if better(a, b) {
			return -1
		}
		return 1
	})
	for _, n := range []int{1, 7, 50, 500, 900} {
		got := topIDs(slices.Clone(all), n)
		k := min(n, len(want))
		if len(got) != k {
			t.Fatalf("n=%d: %d ids, want %d", n, len(got), k)
		}
		for i := range k {
			if got[i] != want[i].id {
				t.Fatalf("n=%d: position %d is %d, want %d", n, i, got[i], want[i].id)
			}
		}
	}
	if got := topIDs(all, 0); len(got) != 0 {
		t.Errorf("n=0 gave %v", got)
	}
}

func TestInt8CosineMatchesAPlainCosineAtEveryLength(t *testing.T) {
	for n := 1; n <= 13; n++ {
		q := make([]float32, n)
		v := make([]byte, n)
		var dot, qq, vv float64
		for j := range n {
			q[j] = float32(j%5) - 1.5
			x := int8((j*53)%255 - 127)
			v[j] = byte(x)
			dot += float64(q[j]) * float64(x)
			qq += float64(q[j]) * float64(q[j])
			vv += float64(x) * float64(x)
		}
		want := 0.0
		if vv != 0 {
			want = dot / (math.Sqrt(qq) * math.Sqrt(vv))
		}
		if got := int8Cosine(q, math.Sqrt(qq), v); math.Abs(got-want) > 1e-6 {
			t.Errorf("n=%d: cosine %v, want %v", n, got, want)
		}
	}
}
