package search

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

func samplePassage() Passage {
	return Passage{
		Government:  "example-town",
		Body:        "Township Committee",
		Kind:        "minutes",
		MeetingDate: sql.NullString{String: "2026-03-02", Valid: true},
		SourceURL:   "https://example.org/minutes-0302.pdf",
		Ext:         "pdf",
		SHA256:      "aa11000000000000000000000000000000000000000000000000000000000000",
		PageStart:   1,
		PageEnd:     1,
		CharStart:   0,
		CharEnd:     56,
		Text:        "The committee discussed the bike lane on Main Street.",
		Score:       0.0325224748810153,
		MatchedBy:   "keyword+vector",
	}
}

func TestSnipCutsAtWordBoundary(t *testing.T) {
	got := snip("one two three four five", 10)
	if got != "one two..." {
		t.Errorf("snip = %q, want %q", got, "one two...")
	}
	if snip("short text", 0) != "short text" {
		t.Error("limit 0 must keep the whole text")
	}
	if snip("  spaced\n\n out  ", 100) != "spaced out" {
		t.Error("whitespace must collapse")
	}
}

func TestSnipCountsCharactersNotBytes(t *testing.T) {
	// Ten accented characters: a byte cut would split one of them.
	got := snip("ééééééééééé", 4)
	if !strings.HasPrefix(got, "éééé") && !strings.HasPrefix(got, "ééé") {
		t.Errorf("snip split a character: %q", got)
	}
}

func TestWrapKeepsLongWordsWhole(t *testing.T) {
	lines := wrap("alpha beta supercalifragilisticexpialidocious gamma", 12)
	want := []string{"alpha beta", "supercalifragilisticexpialidocious", "gamma"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Errorf("wrap = %q, want %q", lines, want)
	}
}

func TestListFormatLabelsAndCitation(t *testing.T) {
	out, err := Render([]Passage{samplePassage()}, FormatList, 400, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Government : example-town",
		"Date       : 2026-03-02",
		"Url        : https://example.org/minutes-0302.pdf#page=1",
		"Score      : 0.0325",
		"Sha256     : aa1100000000 chars 0-56",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list output lacks %q:\n%s", want, out)
		}
	}
}

func TestEmptyResultsReadAsNoMatch(t *testing.T) {
	for _, f := range []string{FormatList, FormatTable} {
		out, _ := Render(nil, f, 400, 100)
		if out != "No matching passages." {
			t.Errorf("%s: got %q", f, out)
		}
	}
	out, _ := Render(nil, FormatJSON, 0, 0)
	if out != "[]" {
		t.Errorf("empty JSON = %q, want []", out)
	}
}

func TestJSONCarriesFullRecord(t *testing.T) {
	out, err := Render([]Passage{samplePassage()}, FormatJSON, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var recs []map[string]any
	if err := json.Unmarshal([]byte(out), &recs); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	r := recs[0]
	if r["meeting_date"] != "2026-03-02" || r["pages"] != "p.1" || r["match"] != "keyword+vector" {
		t.Errorf("record = %v", r)
	}
	if r["score"] != 0.032522 {
		t.Errorf("score = %v, want 0.032522 (rounded to 6 places)", r["score"])
	}
}

func TestJSONNullDate(t *testing.T) {
	p := samplePassage()
	p.MeetingDate = sql.NullString{}
	out, _ := Render([]Passage{p}, FormatJSON, 0, 0)
	if !strings.Contains(out, `"meeting_date": null`) {
		t.Errorf("missing meeting date must be null, got:\n%s", out)
	}
}

func TestCSVHasHeaderAndEscapes(t *testing.T) {
	p := samplePassage()
	p.Text = `He said "yes", then left.`
	out, err := Render([]Passage{p}, FormatCSV, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if lines[0] != "government,body,meeting_date,kind,pages,page_start,page_end,match,score,source_url,sha256,char_start,char_end,text" {
		t.Errorf("header = %q", lines[0])
	}
	if !strings.HasSuffix(out, `"He said ""yes"", then left."`) {
		t.Errorf("text not CSV-escaped: %s", out)
	}
}

func TestTableFormatHasOneLinePerHit(t *testing.T) {
	out, _ := Render([]Passage{samplePassage(), samplePassage()}, FormatTable, 0, 0)
	if n := strings.Count(out, "\n"); n != 2 {
		t.Errorf("table has %d newlines, want 2 (header and two rows, no trailing break)", n)
	}
}

func TestUnknownFormatIsAnError(t *testing.T) {
	if _, err := Render(nil, "xml", 0, 0); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func TestCitationForTextFile(t *testing.T) {
	p := samplePassage()
	p.Ext = "txt"
	if strings.Contains(p.Citation(), "#page") {
		t.Errorf("non-PDF citation has a page anchor: %s", p.Citation())
	}
}
