package search

import (
	"database/sql"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// Every mode fills a limit of 100 when enough documents match, though each document matches in
// several places and gives one passage.
func TestALimitOf100IsFilled(t *testing.T) {
	path := storetest.New(t)
	storetest.AddDocuments(t, path, 110)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, opts := range map[string]Options{
		"pages":  {Mode: ModeKeyword, WholeDocument: true},
		"chunks": {Mode: ModeKeyword, Model: storetest.Model},
		"vector": {Mode: ModeVector, Model: storetest.Model, QueryVec: []float64{0, 0, 1}},
		"hybrid": {Mode: ModeHybrid, Model: storetest.Model, QueryVec: []float64{0, 0, 1}},
	} {
		opts.Limit = 100
		hits, err := Passages(db, "library", opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		seen := map[string]bool{}
		for _, h := range hits {
			seen[h.SHA256] = true
		}
		if len(hits) != 100 || len(seen) != 100 {
			t.Errorf("%s: %d passages of %d documents, want 100 of 100", name, len(hits), len(seen))
		}
	}
}

func TestDepthGrowsWithTheLimit(t *testing.T) {
	for limit, want := range map[int]int{0: 50, 5: 50, 12: 50, 25: 100, 100: 400} {
		if got := (Options{Limit: limit}).depth(); got != want {
			t.Errorf("limit %d ranks %d candidates, want %d", limit, got, want)
		}
	}
}
