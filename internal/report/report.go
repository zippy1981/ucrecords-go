// Package report lists agendas and minutes with their meeting date and the date they were posted,
// as the Python `ucrecords report meetings` does (union-county-records, refactor/integer-keys).
// It reads the published database and never writes.
//
// posted_minus_meeting_days is negative when a document was posted before its meeting.
package report

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/jsonout"
)

// Columns are the output columns, in order. The table view leaves out meeting_id and source_url.
var Columns = []string{
	"government_id", "kind", "meeting_date", "posted_at", "posted_minus_meeting_days",
	"meeting_type", "title", "meeting_id", "source_url",
}

// tableColumns are the columns of the plain-text table.
var tableColumns = []string{
	"government_id", "kind", "meeting_date", "posted_at", "posted_minus_meeting_days",
	"meeting_type", "title",
}

// Row is one document in the report. A field the database holds as NULL is nil, and is null in
// JSON, never "": a document with no known meeting date has "meeting_date": null. In the CSV it is
// an empty cell, and in the table and Markdown views a "-".
type Row struct {
	GovernmentID           string  `json:"government_id"`
	Kind                   string  `json:"kind"`
	MeetingDate            *string `json:"meeting_date"`
	PostedAt               *string `json:"posted_at"`
	PostedMinusMeetingDays *int64  `json:"posted_minus_meeting_days"`
	MeetingType            *string `json:"meeting_type"`
	Title                  *string `json:"title"`
	MeetingID              *string `json:"meeting_id"`
	SourceURL              string  `json:"source_url"`
}

// Filter narrows the rows. Dates are YYYY-MM-DD and compare with the meeting date.
type Filter struct {
	Governments   []string
	Since         string
	Until         string
	MissingPosted bool
}

// Summary is one government's line in the summary report.
type Summary struct {
	GovernmentID                 string   `json:"government_id"`
	Documents                    int      `json:"documents"`
	WithPostedDate               int      `json:"with_posted_date"`
	MedianPostedMinusMeetingDays *float64 `json:"median_posted_minus_meeting_days"`
}

// Meetings reads the report rows from an opened database with the current schema.
func Meetings(db *sql.DB, f Filter) ([]Row, error) {
	if err := validDate(f.Since); err != nil {
		return nil, fmt.Errorf("--since: %w", err)
	}
	if err := validDate(f.Until); err != nil {
		return nil, fmt.Errorf("--until: %w", err)
	}
	// Agendas and minutes only: an attachment is listed under its meeting, not as a document.
	clauses := []string{"d.kind IN ('agenda', 'minutes')"}
	var args []any
	if len(f.Governments) > 0 {
		marks := make([]string, len(f.Governments))
		for i, g := range f.Governments {
			marks[i] = "?"
			args = append(args, g)
		}
		clauses = append(clauses, "d.government_id IN ("+strings.Join(marks, ",")+")")
	}
	if f.Since != "" {
		clauses = append(clauses, "d.meeting_date >= ?")
		args = append(args, f.Since)
	}
	if f.Until != "" {
		clauses = append(clauses, "d.meeting_date <= ?")
		args = append(args, f.Until)
	}
	if f.MissingPosted {
		clauses = append(clauses, "d.posted_at IS NULL")
	}
	query := `SELECT d.government_id, d.kind, d.meeting_date, d.posted_at, m.meeting_type,
	                 d.title, d.meeting_id, d.source_url,
	                 CAST(julianday(substr(d.posted_at, 1, 10))
	                      - julianday(d.meeting_date) AS INTEGER)
	          FROM document_info d
	          LEFT JOIN meeting_status m ON m.meeting_id = d.meeting_id
	          WHERE ` + strings.Join(clauses, " AND ") + `
	          ORDER BY d.government_id, d.meeting_date, d.kind, d.source_url`

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	defer rows.Close()

	out := []Row{}
	for rows.Next() {
		var (
			r                                              Row
			meeting, posted, meetingType, title, meetingID sql.NullString
			lead                                           sql.NullInt64
		)
		if err := rows.Scan(&r.GovernmentID, &r.Kind, &meeting, &posted, &meetingType, &title,
			&meetingID, &r.SourceURL, &lead); err != nil {
			return nil, err
		}
		r.MeetingDate = nullable(meeting)
		r.PostedAt = nullable(posted)
		r.MeetingType = nullable(meetingType)
		r.Title = nullable(title)
		r.MeetingID = nullable(meetingID)
		if lead.Valid {
			v := lead.Int64
			r.PostedMinusMeetingDays = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// nullable is nil for SQL NULL, and a pointer to the value otherwise. An empty string stored in the
// database stays "": only NULL becomes nil.
func nullable(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	v := s.String
	return &v
}

// text is the value, or "" for nil, for the text views.
func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func validDate(s string) error {
	if s == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return fmt.Errorf("%q is not a date in YYYY-MM-DD form", s)
	}
	return nil
}

// Summarize groups the rows by government: documents, how many have a posted date, and the
// median posting lead time.
func Summarize(rows []Row) []Summary {
	groups := map[string][]Row{}
	for _, r := range rows {
		groups[r.GovernmentID] = append(groups[r.GovernmentID], r)
	}
	ids := make([]string, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := make([]Summary, 0, len(ids))
	for _, id := range ids {
		items := groups[id]
		var leads []float64
		for _, r := range items {
			if r.PostedMinusMeetingDays != nil {
				leads = append(leads, float64(*r.PostedMinusMeetingDays))
			}
		}
		s := Summary{GovernmentID: id, Documents: len(items), WithPostedDate: len(leads)}
		if len(leads) > 0 {
			m := median(leads)
			s.MedianPostedMinusMeetingDays = &m
		}
		out = append(out, s)
	}
	return out
}

func median(values []float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// cellText is the raw text for one column of a row; a missing value is "".
func cellText(r Row, column string) string {
	switch column {
	case "government_id":
		return r.GovernmentID
	case "kind":
		return r.Kind
	case "meeting_date":
		return text(r.MeetingDate)
	case "posted_at":
		return text(r.PostedAt)
	case "posted_minus_meeting_days":
		if r.PostedMinusMeetingDays != nil {
			return fmt.Sprint(*r.PostedMinusMeetingDays)
		}
		return ""
	case "meeting_type":
		return text(r.MeetingType)
	case "title":
		return text(r.Title)
	case "meeting_id":
		return text(r.MeetingID)
	case "source_url":
		return r.SourceURL
	}
	return ""
}

// displayText is cellText with "-" for a missing value, for the human-readable views.
func displayText(r Row, column string) string {
	if t := cellText(r, column); t != "" {
		return t
	}
	return "-"
}

// ToTable is a plain-text table of the table columns.
func ToTable(rows []Row) string {
	if len(rows) == 0 {
		return "no documents match"
	}
	widths := make([]int, len(tableColumns))
	for i, c := range tableColumns {
		widths[i] = len(c)
		for _, r := range rows {
			widths[i] = max(widths[i], len(displayText(r, c)))
		}
	}
	line := func(cells []string) string {
		padded := make([]string, len(cells))
		for i, cell := range cells {
			padded[i] = cell + strings.Repeat(" ", widths[i]-len(cell))
		}
		return strings.Join(padded, "  ")
	}
	head := line(tableColumns)
	lines := []string{head, strings.Repeat("-", len(head))}
	for _, r := range rows {
		cells := make([]string, len(tableColumns))
		for i, c := range tableColumns {
			cells[i] = displayText(r, c)
		}
		lines = append(lines, line(cells))
	}
	return strings.Join(lines, "\n")
}

// ToCSV writes every column, with a header line. A missing value is an empty cell.
func ToCSV(rows []Row) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(Columns); err != nil {
		return "", err
	}
	for _, r := range rows {
		record := make([]string, len(Columns))
		for i, c := range Columns {
			record[i] = cellText(r, c)
		}
		if err := w.Write(record); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// ToJSON writes the rows as an indented JSON array.
func ToJSON(rows []Row) (string, error) {
	if rows == nil {
		rows = []Row{}
	}
	return jsonout.Indent(rows)
}

// ToMarkdown is a Markdown document with a count line and a table. Pipes and newlines in cells
// are escaped so each row stays on one line.
func ToMarkdown(rows []Row, title string) string {
	cell := func(s string) string {
		s = strings.ReplaceAll(s, "|", `\|`)
		return strings.ReplaceAll(s, "\n", " ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%d document(s).\n\n", title, len(rows))
	if len(rows) == 0 {
		b.WriteString("No documents match.\n")
		return b.String()
	}
	b.WriteString("| " + strings.Join(Columns, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat("---|", len(Columns)) + "\n")
	for _, r := range rows {
		cells := make([]string, len(Columns))
		for i, c := range Columns {
			cells[i] = cell(displayText(r, c))
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
	return b.String()
}

// SummaryTable is the plain-text summary, one line per government.
func SummaryTable(items []Summary) string {
	lines := []string{fmt.Sprintf("%-18s %9s %12s %12s", "government", "documents", "posted date", "median days")}
	for _, s := range items {
		lines = append(lines, fmt.Sprintf("%-18s %9d %12d %12s",
			s.GovernmentID, s.Documents, s.WithPostedDate, formatMedian(s.MedianPostedMinusMeetingDays)))
	}
	return strings.Join(lines, "\n")
}

// SummaryMarkdown is the summary as a Markdown table.
func SummaryMarkdown(items []Summary) string {
	lines := []string{
		"# Meeting summary", "",
		"| government | documents | with posted date | median days |",
		"|---|---|---|---|",
	}
	for _, s := range items {
		lines = append(lines, fmt.Sprintf("| %s | %d | %d | %s |",
			s.GovernmentID, s.Documents, s.WithPostedDate, formatMedian(s.MedianPostedMinusMeetingDays)))
	}
	return strings.Join(lines, "\n") + "\n"
}

func formatMedian(m *float64) string {
	if m == nil {
		return "-"
	}
	return fmt.Sprintf("%g", *m)
}
