package search

import (
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/store"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// Keyword search reads only the chunk set of the run it is asked for. The fixture has the nomic-1200
// set (chunks 1 to 3, body only); AddSmallSet adds minilm-256 (chunk 4, with a header).
func TestKeywordSearchReadsOnlyTheChosenRunsChunkSet(t *testing.T) {
	path := storetest.New(t)
	storetest.AddSmallSet(t, path)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	small, err := Passages(db, "bike lane", Options{Mode: ModeKeyword, Model: storetest.SmallModel, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(small) != 1 || small[0].ChunkID != 4 {
		t.Fatalf("small run: want only chunk 4, got %+v", small)
	}
	if !strings.HasPrefix(small[0].Text, "Example City | City Council") {
		t.Errorf("the small set's chunk should carry its header, got %q", small[0].Text)
	}

	nomic, err := Passages(db, "bike lane", Options{Mode: ModeKeyword, Model: storetest.Model, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(nomic) == 0 {
		t.Fatal("default run: want passages from the nomic set")
	}
	for _, p := range nomic {
		if p.ChunkID == 4 || strings.HasPrefix(p.Text, "Example City |") {
			t.Errorf("default run returned a small-set chunk: %+v", p)
		}
	}
}

// A model with no run is searched in full: there is no set to read.
func TestAModelWithNoRunIsNotFilteredBySet(t *testing.T) {
	path := storetest.New(t)
	storetest.AddSmallSet(t, path)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := Passages(db, "bike lane", Options{Mode: ModeKeyword, Model: "no-such-model", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, p := range all {
		seen[p.ChunkID] = true
	}
	// Chunks 3 and 4 are the same document, and a search keeps one passage per document. So the
	// check is: the first set's document is there, and the second set's document is too (as 3 or 4).
	if !seen[1] || !(seen[3] || seen[4]) {
		t.Errorf("want passages from both sets, got %v", seen)
	}
}
