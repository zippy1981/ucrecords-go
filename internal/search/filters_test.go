package search

import (
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// The fixture: chunk 1 is example-town minutes (2026-03-02), chunk 2 is the same document, chunk 3
// is example-city agenda (2026-04-01). Each filter below keeps or removes those documents, and each
// test checks both sides.

func keyword(t *testing.T, f Filters) []int64 {
	t.Helper()
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{Mode: ModeKeyword, Filters: f, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, h := range hits {
		ids = append(ids, h.ChunkID)
	}
	return ids
}

func vector(t *testing.T, f Filters) []int64 {
	t.Helper()
	db := open(t)
	hits, err := Passages(db, "bike lane", Options{
		Mode: ModeVector, QueryVec: []float64{1, 0, 0}, Model: storetest.Model, Filters: f, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, h := range hits {
		ids = append(ids, h.ChunkID)
	}
	return ids
}

func TestGovernmentFilterKeepsOrRemoves(t *testing.T) {
	if got := keyword(t, Filters{Governments: []string{"example-town"}}); len(got) != 1 || got[0] != 1 {
		t.Errorf("keyword example-town = %v, want [1]", got)
	}
	if got := keyword(t, Filters{Governments: []string{"roselle-park"}}); len(got) != 0 {
		t.Errorf("keyword unknown town = %v, want none", got)
	}
	if got := vector(t, Filters{Governments: []string{"example-city"}}); len(got) != 1 || got[0] != 3 {
		t.Errorf("vector example-city = %v, want [3]", got)
	}
}

func TestKindFilterKeepsOrRemoves(t *testing.T) {
	if got := keyword(t, Filters{Kinds: []string{"minutes"}}); len(got) != 1 || got[0] != 1 {
		t.Errorf("keyword minutes = %v, want [1]", got)
	}
	if got := keyword(t, Filters{Kinds: []string{"attachment", "resolution"}}); len(got) != 0 {
		t.Errorf("keyword attachment/resolution = %v, want none", got)
	}
	if got := vector(t, Filters{Kinds: []string{"agenda"}}); len(got) != 1 || got[0] != 3 {
		t.Errorf("vector agenda = %v, want [3]", got)
	}
}

func TestDateFilterKeepsOrRemoves(t *testing.T) {
	if got := keyword(t, Filters{Since: "2026-01-01", Until: "2026-03-31"}); len(got) != 1 || got[0] != 1 {
		t.Errorf("keyword Jan-Mar = %v, want [1]", got)
	}
	if got := keyword(t, Filters{Since: "2026-04-02"}); len(got) != 0 {
		t.Errorf("keyword since 2026-04-02 = %v, want none", got)
	}
	if got := vector(t, Filters{Until: "2026-02-28"}); len(got) != 0 {
		t.Errorf("vector until 2026-02-28 = %v, want none", got)
	}
}

func TestFiltersCombine(t *testing.T) {
	keep := Filters{Governments: []string{"example-town"}, Kinds: []string{"minutes"}, Since: "2026-03-01"}
	if got := keyword(t, keep); len(got) != 1 {
		t.Errorf("combined keep = %v, want one passage", got)
	}
	drop := Filters{Governments: []string{"example-town"}, Kinds: []string{"agenda"}}
	if got := keyword(t, drop); len(got) != 0 {
		t.Errorf("combined drop = %v, want none", got)
	}
}

func TestFilterClauseBindsEveryValueInOrder(t *testing.T) {
	clause, params := Filters{
		Governments: []string{"example-town"}, Kinds: []string{"minutes", "agenda"}, Since: "2026-01-01",
	}.clause()
	want := "d.government_id IN (?) AND d.kind IN (?,?) AND d.meeting_date >= ?"
	if clause != want {
		t.Errorf("clause = %q, want %q", clause, want)
	}
	if strings.Join(toStrings(params), "|") != "example-town|agenda|minutes|2026-01-01" {
		t.Errorf("params = %v", params)
	}
	if c, _ := (Filters{}).clause(); c != "1 = 1" {
		t.Errorf("empty clause = %q", c)
	}
}

func TestEmptyFiltersAreInactive(t *testing.T) {
	if (Filters{}).Active() {
		t.Error("empty filters reported active")
	}
	if !(Filters{Since: "2026-01-01"}).Active() {
		t.Error("date filter not reported active")
	}
}

func TestEveryKindIsKnown(t *testing.T) {
	for _, k := range DocumentKinds {
		if !IsDocumentKind(k) {
			t.Errorf("%s is listed but not known", k)
		}
	}
	if IsDocumentKind("budget") {
		t.Error("budget accepted as a kind")
	}
}

func toStrings(params []any) []string {
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = p.(string)
	}
	return out
}

func TestGovernmentFilterMatchesAnyOfAList(t *testing.T) {
	got := keyword(t, Filters{Governments: []string{"example-town", "example-city"}})
	if len(got) != 2 {
		t.Errorf("both governments = %v, want both passages", got)
	}
	clause, params := Filters{Governments: []string{"a", "b", "c"}}.clause()
	if clause != "d.government_id IN (?,?,?)" || len(params) != 3 {
		t.Errorf("clause = %q, params %v", clause, params)
	}
}
