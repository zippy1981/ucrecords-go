package report

import (
	"database/sql"
	"encoding/json"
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

func TestMeetingsLeadTimeAndOrder(t *testing.T) {
	rows, err := Meetings(open(t), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	// Ordered by government, then meeting date: example-city, then example-town by date.
	if rows[0].GovernmentID != "example-city" || text(rows[1].MeetingDate) != "2026-02-02" {
		t.Errorf("order wrong: %+v", rows)
	}
	// Minutes posted 2026-03-05 for a 2026-03-02 meeting: three days after.
	var minutes Row
	for _, r := range rows {
		if r.Kind == "minutes" {
			minutes = r
		}
	}
	if minutes.PostedMinusMeetingDays == nil || *minutes.PostedMinusMeetingDays != 3 {
		t.Errorf("lead time = %v, want 3", minutes.PostedMinusMeetingDays)
	}
	// The agenda posted on 2026-01-30 for a 2026-02-02 meeting: negative, posted before.
	for _, r := range rows {
		if text(r.MeetingDate) == "2026-02-02" && (r.PostedMinusMeetingDays == nil || *r.PostedMinusMeetingDays != -3) {
			t.Errorf("early-posted lead time = %v, want -3", r.PostedMinusMeetingDays)
		}
	}
}

func TestMeetingsFilters(t *testing.T) {
	db := open(t)
	cases := []struct {
		name string
		f    Filter
		want int
	}{
		{"government", Filter{Governments: []string{"example-city"}}, 1},
		{"since", Filter{Since: "2026-03-01"}, 2},
		{"until", Filter{Until: "2026-02-28"}, 1},
		{"missing posted date", Filter{MissingPosted: true}, 1},
	}
	for _, c := range cases {
		rows, err := Meetings(db, c.f)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(rows) != c.want {
			t.Errorf("%s: got %d rows, want %d", c.name, len(rows), c.want)
		}
	}
}

func TestBadDateIsRejected(t *testing.T) {
	if _, err := Meetings(open(t), Filter{Since: "March 1"}); err == nil {
		t.Fatal("a non-date --since was accepted")
	}
}

func TestSummarizeMedian(t *testing.T) {
	rows, _ := Meetings(open(t), Filter{})
	items := Summarize(rows)
	if len(items) != 2 {
		t.Fatalf("got %d governments, want 2", len(items))
	}
	town := items[1] // example-town sorts after example-city
	if town.GovernmentID != "example-town" || town.Documents != 2 || town.WithPostedDate != 2 {
		t.Errorf("example-town summary = %+v", town)
	}
	// Leads are 3 and -3, so the median is 0.
	if town.MedianPostedMinusMeetingDays == nil || *town.MedianPostedMinusMeetingDays != 0 {
		t.Errorf("median = %v, want 0", town.MedianPostedMinusMeetingDays)
	}
	city := items[0]
	if city.WithPostedDate != 0 || city.MedianPostedMinusMeetingDays != nil {
		t.Errorf("city with no posted dates = %+v", city)
	}
}

func TestMedianOfEvenCountIsAverage(t *testing.T) {
	if got := median([]float64{1, 2, 4, 10}); got != 3 {
		t.Errorf("median = %v, want 3", got)
	}
}

func TestMarkdownEscapesPipes(t *testing.T) {
	rows, _ := Meetings(open(t), Filter{Governments: []string{"example-town"}})
	out := ToMarkdown(rows, "Meeting report")
	if !strings.Contains(out, `Minutes \| March 2`) {
		t.Errorf("pipe in title not escaped:\n%s", out)
	}
	if !strings.HasPrefix(out, "# Meeting report\n\n2 document(s).") {
		t.Errorf("header wrong:\n%s", out)
	}
}

func TestTableAndCSVOutputs(t *testing.T) {
	rows, _ := Meetings(open(t), Filter{})
	table := ToTable(rows)
	if strings.Contains(table, "source_url") {
		t.Error("table must leave out source_url")
	}
	if !strings.Contains(table, "example-city") {
		t.Errorf("table lacks data:\n%s", table)
	}
	csvText, err := ToCSV(rows)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(csvText, "government_id,kind,meeting_date,posted_at,posted_minus_meeting_days,meeting_type,title,meeting_id,source_url\n") {
		t.Errorf("csv header wrong:\n%s", csvText)
	}
	// The agenda with no posted date has empty date and lead-time cells, not "-".
	if !strings.Contains(csvText, "agenda,2026-04-01,,,Official,") {
		t.Errorf("csv blank cells wrong:\n%s", csvText)
	}
}

func TestEmptyReport(t *testing.T) {
	rows, err := Meetings(open(t), Filter{Governments: []string{"nobody"}})
	if err != nil {
		t.Fatal(err)
	}
	if ToTable(rows) != "no documents match" {
		t.Errorf("empty table = %q", ToTable(rows))
	}
	js, _ := ToJSON(rows)
	if js != "[]" {
		t.Errorf("empty JSON = %q, want []", js)
	}
}

// The fields that can be NULL in the database. Each must be null in JSON when it is missing.
var nullableFields = []string{
	"meeting_date", "posted_at", "posted_minus_meeting_days", "meeting_type", "title", "meeting_id",
}

// withMissing is the test database plus two agendas of example-city:
//   - https://example.org/undated.pdf: no meeting date, title, posted date or meeting;
//   - https://example.org/blank-title.pdf: a title stored as "" (not NULL), dated 2026-05-01.
func withMissing(t *testing.T) *sql.DB {
	t.Helper()
	db := open(t)
	if _, err := db.Exec(`INSERT INTO documents (id, sha256, ext, bytes, government_id, body, kind_id,
		meeting_date, title, source_url, fetched_at, page_count, text_source_id, posted_at, meeting_id,
		parent_kind_id) VALUES
		(10, 'SHA_UNDATED', 'pdf', 10, 2, 'City Council', 1, NULL, NULL,
		 'https://example.org/undated.pdf', '2026-05-02T00:00:00Z', 1, 1, NULL, NULL, -1),
		(11, 'SHA_BLANK', 'pdf', 10, 2, 'City Council', 1, '2026-05-01', '',
		 'https://example.org/blank-title.pdf', '2026-05-02T00:00:00Z', 1, 1, NULL, NULL, -1)`); err != nil {
		t.Fatal(err)
	}
	return db
}

// jsonRows is the report's JSON, decoded, by source URL.
func jsonRows(t *testing.T, rows []Row) (map[string]map[string]any, string) {
	t.Helper()
	text, err := ToJSON(rows)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		t.Fatalf("report JSON does not parse: %v\n%s", err, text)
	}
	out := map[string]map[string]any{}
	for _, r := range decoded {
		out[r["source_url"].(string)] = r
	}
	return out, text
}

func TestJSONWritesNullForEveryMissingField(t *testing.T) {
	rows, err := Meetings(withMissing(t), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	byURL, _ := jsonRows(t, rows)
	undated, ok := byURL["https://example.org/undated.pdf"]
	if !ok {
		t.Fatal("the undated agenda is not in the report")
	}
	for _, field := range nullableFields {
		value, present := undated[field]
		if !present {
			t.Errorf("%s: missing from the row; want it present as null", field)
			continue
		}
		if value != nil {
			t.Errorf("%s = %#v, want null", field, value)
		}
	}
	if undated["government_id"] != "example-city" || undated["kind"] != "agenda" {
		t.Errorf("required fields = %v, %v", undated["government_id"], undated["kind"])
	}
}

func TestJSONNeverWritesAnEmptyStringForNull(t *testing.T) {
	rows, _ := Meetings(withMissing(t), Filter{})
	var undated []Row
	for _, r := range rows {
		if r.SourceURL == "https://example.org/undated.pdf" {
			undated = append(undated, r)
		}
	}
	_, text := jsonRows(t, undated)
	for _, field := range nullableFields {
		if !strings.Contains(text, `"`+field+`": null`) {
			t.Errorf("%s is not written as null:\n%s", field, text)
		}
		if strings.Contains(text, `"`+field+`": ""`) || strings.Contains(text, `"`+field+`":""`) {
			t.Errorf("%s is written as \"\" for a missing value:\n%s", field, text)
		}
	}
}

func TestJSONEachFixtureNullIsNull(t *testing.T) {
	// The fixture's own gaps: the April 1 agenda has no posted date, and the February 2 agenda
	// has no meeting (so no meeting id or type).
	rows, _ := Meetings(open(t), Filter{})
	byURL, _ := jsonRows(t, rows)
	april := byURL["https://example.org/agenda-0401.pdf"]
	if april["posted_at"] != nil {
		t.Errorf("April agenda posted_at = %#v, want null", april["posted_at"])
	}
	if april["posted_minus_meeting_days"] != nil {
		t.Errorf("April agenda posted_minus_meeting_days = %#v, want null", april["posted_minus_meeting_days"])
	}
	if april["meeting_type"] != "Official" {
		t.Errorf("April agenda meeting_type = %#v, want Official", april["meeting_type"])
	}
	feb := byURL["https://example.org/agenda-0202.pdf"]
	if feb["meeting_id"] != nil {
		t.Errorf("February agenda meeting_id = %#v, want null", feb["meeting_id"])
	}
	if feb["meeting_type"] != nil {
		t.Errorf("February agenda meeting_type = %#v, want null", feb["meeting_type"])
	}
	if feb["posted_at"] != "2026-01-30T12:00:00" {
		t.Errorf("February agenda posted_at = %#v, want 2026-01-30T12:00:00", feb["posted_at"])
	}
}

func TestJSONKeepsEveryValueThatIsPresent(t *testing.T) {
	rows, _ := Meetings(open(t), Filter{})
	byURL, _ := jsonRows(t, rows)
	minutes := byURL["https://example.org/minutes-0302.pdf"]
	want := map[string]any{
		"government_id":             "example-town",
		"kind":                      "minutes",
		"meeting_date":              "2026-03-02",
		"posted_at":                 "2026-03-05T09:00:00",
		"posted_minus_meeting_days": float64(3),
		"meeting_type":              "Regular",
		"title":                     "Minutes | March 2",
		"meeting_id":                "example-town:township-committee:2026-03-02",
		"source_url":                "https://example.org/minutes-0302.pdf",
	}
	for field, value := range want {
		if minutes[field] != value {
			t.Errorf("%s = %#v, want %#v", field, minutes[field], value)
		}
	}
	if len(minutes) != len(Columns) {
		t.Errorf("row has %d fields, want the %d columns: %v", len(minutes), len(Columns), minutes)
	}
}

func TestAnEmptyStringInTheDatabaseStaysEmptyNotNull(t *testing.T) {
	rows, _ := Meetings(withMissing(t), Filter{})
	byURL, _ := jsonRows(t, rows)
	blank := byURL["https://example.org/blank-title.pdf"]
	if title, present := blank["title"]; !present || title != "" {
		t.Errorf("title = %#v (present %v), want \"\"", title, present)
	}
	if blank["meeting_date"] != "2026-05-01" {
		t.Errorf("meeting_date = %#v, want 2026-05-01", blank["meeting_date"])
	}
}

func TestMissingFieldsInTheTextViews(t *testing.T) {
	rows, _ := Meetings(withMissing(t), Filter{Governments: []string{"example-city"}})
	var undated Row
	for _, r := range rows {
		if r.SourceURL == "https://example.org/undated.pdf" {
			undated = r
		}
	}
	if undated.MeetingDate != nil || undated.Title != nil || undated.PostedAt != nil ||
		undated.MeetingType != nil || undated.MeetingID != nil || undated.PostedMinusMeetingDays != nil {
		t.Fatalf("undated row has a value where the database has NULL: %+v", undated)
	}
	// CSV: an empty cell for each missing value.
	csvText, err := ToCSV([]Row{undated})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimSpace(csvText), "\n")[1]; got != "example-city,agenda,,,,,,,https://example.org/undated.pdf" {
		t.Errorf("csv row = %q", got)
	}
	// Table and Markdown: "-" for each missing value.
	for _, c := range []string{"meeting_date", "posted_at", "posted_minus_meeting_days", "meeting_type", "title", "meeting_id"} {
		if got := displayText(undated, c); got != "-" {
			t.Errorf("display %s = %q, want -", c, got)
		}
	}
	md := ToMarkdown([]Row{undated}, "r")
	if !strings.Contains(md, "| example-city | agenda | - | - | - | - | - | - | https://example.org/undated.pdf |") {
		t.Errorf("markdown row wrong:\n%s", md)
	}
}

func TestSummaryCountsARowWithNoMeetingDate(t *testing.T) {
	rows, _ := Meetings(withMissing(t), Filter{Governments: []string{"example-city"}})
	items := Summarize(rows)
	if len(items) != 1 || items[0].Documents != 3 || items[0].WithPostedDate != 0 {
		t.Errorf("summary = %+v, want 3 documents, 0 posted", items)
	}
	if items[0].MedianPostedMinusMeetingDays != nil {
		t.Errorf("median = %v, want nil", *items[0].MedianPostedMinusMeetingDays)
	}
}

func TestNullableAndText(t *testing.T) {
	if nullable(sql.NullString{}) != nil {
		t.Error("NULL must be nil")
	}
	if v := nullable(sql.NullString{String: "", Valid: true}); v == nil || *v != "" {
		t.Errorf("an empty value must be \"\", got %v", v)
	}
	if v := nullable(sql.NullString{String: "x", Valid: true}); v == nil || *v != "x" {
		t.Errorf("value = %v, want x", v)
	}
	s := "y"
	if text(nil) != "" || text(&s) != "y" {
		t.Errorf("text(nil) = %q, text(&y) = %q", text(nil), text(&s))
	}
}
