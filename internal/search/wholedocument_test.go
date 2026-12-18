package search

import (
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// The fixture's February agenda (SHA_CC) has a page about the budget and no chunks, so only a
// search over whole pages can find it.
func TestWholeDocumentFindsADocumentWithNoChunks(t *testing.T) {
	db := open(t)
	chunks, err := Passages(db, "budget", Options{Mode: ModeKeyword, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Fatalf("chunk search found %d passages for a document with no chunks", len(chunks))
	}
	pages, err := Passages(db, "budget", Options{Mode: ModeKeyword, Limit: 5, WholeDocument: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Text != "Agenda item: budget introduction." {
		t.Fatalf("whole-document search = %+v, want the budget page", pages)
	}
	if pages[0].MatchedBy != ModeKeyword || pages[0].Score <= 0 {
		t.Errorf("MatchedBy %q, Score %v", pages[0].MatchedBy, pages[0].Score)
	}
}

func TestWholeDocumentPassageIsAPageWithItsOffsetsInTheDocumentText(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "roll call", Options{Mode: ModeKeyword, Limit: 5, WholeDocument: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("got %d hits, want the minutes' second page: %+v", len(hits), hits)
	}
	h := hits[0]
	first := "The committee discussed the bike lane on Main Street."
	second := "Resolution adopted by roll call."
	if h.PageStart != 2 || h.PageEnd != 2 || h.Text != second {
		t.Errorf("page %d-%d %q, want page 2 %q", h.PageStart, h.PageEnd, h.Text, second)
	}
	start := len(first) + len(pageSeparator)
	if h.CharStart != start || h.CharEnd != start+len(second) {
		t.Errorf("chars %d-%d, want %d-%d", h.CharStart, h.CharEnd, start, start+len(second))
	}
	want := "https://example.org/minutes-0302.pdf#page=2 (p.2, sha256:"
	if got := h.Citation(); len(got) < len(want) || got[:len(want)] != want {
		t.Errorf("citation %q, want prefix %q", got, want)
	}
}

func TestWholeDocumentGivesOnePassagePerDocument(t *testing.T) {
	db := open(t)
	// "bike" is on the minutes' first page and "roll" on its second: one document, two pages.
	hits, err := Passages(db, "bike roll", Options{Mode: ModeKeyword, Limit: 10, WholeDocument: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, h := range hits {
		seen[h.SHA256]++
	}
	for sha, n := range seen {
		if n > 1 {
			t.Errorf("document %s returned %d passages, want 1", sha[:4], n)
		}
	}
	if len(seen) != 2 {
		t.Errorf("found %d documents, want 2 (the minutes and the April agenda)", len(seen))
	}
}

func TestWholeDocumentKeepsTheFilters(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{
		Mode: ModeKeyword, Limit: 5, WholeDocument: true,
		Filters: Filters{Governments: []string{"example-city"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Government != "example-city" {
		t.Fatalf("hits = %+v, want only example-city", hits)
	}
}

func TestWholeDocumentLeavesHybridOnChunks(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{
		Mode: ModeHybrid, QueryVec: []float64{1, 0, 0}, Model: storetest.Model, Limit: 5,
		WholeDocument: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.ChunkID == 0 || h.MatchedBy != "keyword+vector" {
			t.Errorf("hybrid hit is not a fused chunk: %+v", h)
		}
	}
}

func TestWholeDocumentIsOnUnlessTheSettingTurnsItOff(t *testing.T) {
	cases := map[string]bool{
		"": true, "1": true, "true": true, "yes": true,
		"0": false, "false": false, "FALSE": false, " no ": false, "off": false,
	}
	for value, want := range cases {
		getenv := func(key string) string {
			if key != WholeDocumentEnv {
				t.Errorf("read %q, want %q", key, WholeDocumentEnv)
			}
			return value
		}
		if got := WholeDocumentFromEnv(getenv); got != want {
			t.Errorf("%s=%q: got %v, want %v", WholeDocumentEnv, value, got, want)
		}
	}
}
