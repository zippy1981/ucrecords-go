package search

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestFTSQueryQuotesEveryWord(t *testing.T) {
	cases := map[string]string{
		"bike lane":      `"bike" OR "lane"`,
		`roll-call; "x"`: `"roll" OR "call" OR "x"`,
		"Café 12":        `"Café" OR "12"`,
		"   ":            `""`,
		"DROP TABLE; --": `"DROP" OR "TABLE"`,
	}
	for in, want := range cases {
		if got := FTSQuery(in); got != want {
			t.Errorf("FTSQuery(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestKeywordPassagesRankAndCite(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{Mode: ModeKeyword, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	// The two documents that mention the bike lane; one passage each.
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if h.MatchedBy != ModeKeyword {
			t.Errorf("MatchedBy = %q, want keyword", h.MatchedBy)
		}
		if h.SHA256 == "" || h.SourceURL == "" {
			t.Errorf("hit lacks provenance: %+v", h)
		}
	}
	if !strings.Contains(hits[0].Citation(), "#page=1") {
		t.Errorf("PDF citation lacks a page anchor: %s", hits[0].Citation())
	}
}

func TestOnePassagePerDocument(t *testing.T) {
	db := open(t)
	// "roll" and "bike" both occur in the same document (aa11) across two chunks.
	hits, err := Passages(db, "bike OR roll", Options{Mode: ModeKeyword, Limit: 10})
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
}

func TestGovernmentFilter(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "bike", Options{Mode: ModeKeyword, Government: "example-city", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Government != "example-city" {
		t.Fatalf("filter returned %+v, want the one example-city passage", hits)
	}
}

func TestVectorRankingUsesCosine(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "anything", Options{
		Mode:     ModeVector,
		QueryVec: []float64{1, 0, 0},
		Model:    storetest.Model,
		Limit:    3,
	})
	if err != nil {
		t.Fatal(err)
	}
	// aa11:0000 is identical to the query, bb22:0000 is close, aa11:0001 is orthogonal.
	// aa11:0001 shares a document with aa11:0000, so it is dropped by the per-document rule.
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2 (one per document): %+v", len(hits), hits)
	}
	if hits[0].ChunkID != "aa11:0000" || hits[1].ChunkID != "bb22:0000" {
		t.Errorf("order = %s, %s; want aa11:0000, bb22:0000", hits[0].ChunkID, hits[1].ChunkID)
	}
	if hits[0].MatchedBy != ModeVector {
		t.Errorf("MatchedBy = %q, want vector", hits[0].MatchedBy)
	}
}

func TestHybridFusesBothRankings(t *testing.T) {
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{
		Mode:     ModeHybrid,
		QueryVec: []float64{1, 0, 0},
		Model:    storetest.Model,
		Limit:    5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2 (the two bike-lane documents): %+v", len(hits), hits)
	}
	// Both bike-lane chunks rank first in one mode and second in the other, so their fused
	// scores tie. The test checks the set, not the order between them.
	ids := map[string]bool{hits[0].ChunkID: true, hits[1].ChunkID: true}
	if !ids["aa11:0000"] || !ids["bb22:0000"] {
		t.Errorf("hits = %v, want aa11:0000 and bb22:0000", ids)
	}
	for _, h := range hits {
		if h.MatchedBy != "keyword+vector" {
			t.Errorf("%s MatchedBy = %q, want keyword+vector", h.ChunkID, h.MatchedBy)
		}
	}
	if hits[0].Score < hits[1].Score {
		t.Errorf("scores not descending: %v then %v", hits[0].Score, hits[1].Score)
	}
}

func TestVectorNeedsVectorAndModel(t *testing.T) {
	db := open(t)
	if _, err := Passages(db, "x", Options{Mode: ModeVector}); err == nil {
		t.Fatal("vector search without a query vector did not fail")
	}
}

func TestDimensionMismatchIsAnError(t *testing.T) {
	db := open(t)
	_, err := Passages(db, "x", Options{Mode: ModeVector, QueryVec: []float64{1, 0}, Model: storetest.Model})
	if err == nil || !strings.Contains(err.Error(), "dimensions") {
		t.Fatalf("error = %v, want a dimensions error", err)
	}
}

func TestPagesSearch(t *testing.T) {
	db := open(t)
	hits, err := Pages(db, "bike", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d page hits, want 2", len(hits))
	}
	for _, h := range hits {
		if !strings.Contains(h.Snippet, "[bike]") {
			t.Errorf("snippet does not mark the match: %q", h.Snippet)
		}
	}
	// example-town has one bike-lane page (aa11, page 1), and nothing from example-city.
	town, err := Pages(db, "bike", "example-town", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(town) != 1 || town[0].Government != "example-town" || town[0].PageNo != 1 {
		t.Errorf("example-town filter = %+v, want its one bike-lane page", town)
	}
}

func TestPagesReportsFTSSyntaxErrors(t *testing.T) {
	db := open(t)
	// Like the Python tool, the query goes to FTS5 unchanged, so unbalanced quotes are an error.
	if _, err := Pages(db, `"unclosed`, "", 10); err == nil {
		t.Fatal("expected an FTS5 syntax error")
	}
}
