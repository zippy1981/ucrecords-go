// Package report lists documents with their meeting date and the date they were posted, as the
// Python `ucrecords report meetings` does. It reads the published database and never writes.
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

// Columns are the output columns, in order. source_url is last and is left out of tables.
var Columns = []string{
	"government_id", "kind", "meeting_date", "posted_at", "posted_minus_meeting_days", "title", "source_url",
}

// Row is one document in the report.
type Row struct {
	GovernmentID           string `json:"government_id"`
	Kind                   string `json:"kind"`
	MeetingDate            string `json:"meeting_date"`
	PostedAt               string `json:"posted_at"`
	PostedMinusMeetingDays *int64 `json:"posted_minus_meeting_days"`
	Title                  string `json:"title"`
	SourceURL              string `json:"source_url"`
}

// Filter narrows the rows. Dates are YYYY-MM-DD and compare with the meeting date.
type Filter struct {
	Government    string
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

// Meetings reads the report rows from an opened database.
func Meetings(db *sql.DB, f Filter) ([]Row, error) {
	if err := validDate(f.Since); err != nil {
		return nil, fmt.Errorf("--since: %w", err)
	}
	if err := validDate(f.Until); err != nil {
		return nil, fmt.Errorf("--until: %w", err)
	}
	// Databases built before posted dates existed have no posted_at column.
	for _, col := range []string{"posted_at"} {
		ok, err := hasColumn(db, "documents", col)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("the database has no %s column (it predates posted dates); rebuild it with `ucrecords serve`", col)
		}
	}
	var (
		clauses = []string{"1=1"}
		args    []any
	)
	if f.Government != "" {
		clauses = append(clauses, "government_id = ?")
		args = append(args, f.Government)
	}
	if f.Since != "" {
		clauses = append(clauses, "meeting_date >= ?")
		args = append(args, f.Since)
	}
	if f.Until != "" {
		clauses = append(clauses, "meeting_date <= ?")
		args = append(args, f.Until)
	}
	if f.MissingPosted {
		clauses = append(clauses, "posted_at IS NULL")
	}
	query := `SELECT government_id, kind, meeting_date, posted_at, title, source_url,
	                 CAST(julianday(substr(posted_at, 1, 10)) - julianday(meeting_date) AS INTEGER)
	          FROM documents WHERE ` + strings.Join(clauses, " AND ") + `
	          ORDER BY government_id, meeting_date, kind, source_url`

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	defer rows.Close()

	out := []Row{}
	for rows.Next() {
		var (
			r                              Row
			meeting, posted, title, source sql.NullString
			lead                           sql.NullInt64
		)
		if err := rows.Scan(&r.GovernmentID, &r.Kind, &meeting, &posted, &title, &source, &lead); err != nil {
			return nil, err
		}
		r.MeetingDate = meeting.String
		r.PostedAt = posted.String
		r.Title = title.String
		r.SourceURL = source.String
		if lead.Valid {
			v := lead.Int64
			r.PostedMinusMeetingDays = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// hasColumn reports whether a table has the named column.
func hasColumn(db *sql.DB, table, column string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0, err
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

// cellText is the text for one column of a row, with "-" for a missing value.
func cellText(r Row, column string) string {
	var text string
	switch column {
	case "government_id":
		text = r.GovernmentID
	case "kind":
		text = r.Kind
	case "meeting_date":
		text = r.MeetingDate
	case "posted_at":
		text = r.PostedAt
	case "posted_minus_meeting_days":
		if r.PostedMinusMeetingDays != nil {
			text = fmt.Sprint(*r.PostedMinusMeetingDays)
		}
	case "title":
		text = r.Title
	case "source_url":
		text = r.SourceURL
	}
	if text == "" {
		return "-"
	}
	return text
}

// ToTable is a plain-text table of every column except source_url.
func ToTable(rows []Row) string {
	if len(rows) == 0 {
		return "no documents match"
	}
	cols := Columns[:len(Columns)-1]
	widths := make([]int, len(cols))
	for i, c := range cols {
		widths[i] = len(c)
		for _, r := range rows {
			widths[i] = max(widths[i], len(cellText(r, c)))
		}
	}
	line := func(cells []string) string {
		padded := make([]string, len(cells))
		for i, cell := range cells {
			padded[i] = cell + strings.Repeat(" ", widths[i]-len(cell))
		}
		return strings.Join(padded, "  ")
	}
	head := line(cols)
	lines := []string{head, strings.Repeat("-", len(head))}
	for _, r := range rows {
		cells := make([]string, len(cols))
		for i, c := range cols {
			cells[i] = cellText(r, c)
		}
		lines = append(lines, line(cells))
	}
	return strings.Join(lines, "\n")
}

// ToCSV writes every column, with a header line.
func ToCSV(rows []Row) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(Columns); err != nil {
		return "", err
	}
	for _, r := range rows {
		record := make([]string, len(Columns))
		for i, c := range Columns {
			record[i] = rawText(r, c)
		}
		if err := w.Write(record); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// rawText is a cell's value without the "-" placeholder, for machine-readable output.
func rawText(r Row, column string) string {
	if column == "posted_minus_meeting_days" && r.PostedMinusMeetingDays == nil {
		return ""
	}
	t := cellText(r, column)
	if t == "-" {
		return ""
	}
	return t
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
			cells[i] = cell(cellText(r, c))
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
