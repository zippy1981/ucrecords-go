package report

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

func TestMeetingsLeadTimeAndOrder(t *testing.T) {
	rows, err := Meetings(open(t), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	// Ordered by government, then meeting date: example-city, then example-town by date.
	if rows[0].GovernmentID != "example-city" || rows[1].MeetingDate != "2026-02-02" {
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
		if r.MeetingDate == "2026-02-02" && (r.PostedMinusMeetingDays == nil || *r.PostedMinusMeetingDays != -3) {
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
