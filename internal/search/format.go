package search

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zippy1981/ucrecords-go/internal/jsonout"
)

// Output formats for passage hits. They match the Python `ucrecords ask --format` output.
const (
	FormatList  = "list"
	FormatTable = "table"
	FormatJSON  = "json"
	FormatCSV   = "csv"
)

// DefaultTextChars is how much passage text the list and table formats show.
const DefaultTextChars = 400

const tableSnippet = 60

// Record is one passage as a flat object with the full text and every provenance field.
type Record struct {
	Government  string  `json:"government"`
	Body        string  `json:"body"`
	MeetingDate *string `json:"meeting_date"`
	Kind        string  `json:"kind"`
	Pages       string  `json:"pages"`
	PageStart   int     `json:"page_start"`
	PageEnd     int     `json:"page_end"`
	Match       string  `json:"match"`
	Score       float64 `json:"score"`
	SourceURL   string  `json:"source_url"`
	SHA256      string  `json:"sha256"`
	CharStart   int     `json:"char_start"`
	CharEnd     int     `json:"char_end"`
	Text        string  `json:"text"`
}

// RecordOf converts a passage to its output record.
func RecordOf(p Passage) Record {
	pages := fmt.Sprintf("p.%d", p.PageStart)
	if p.PageStart != p.PageEnd {
		pages = fmt.Sprintf("pp.%d-%d", p.PageStart, p.PageEnd)
	}
	var date *string
	if p.MeetingDate.Valid {
		d := p.MeetingDate.String
		date = &d
	}
	return Record{
		Government:  p.Government,
		Body:        p.Body,
		MeetingDate: date,
		Kind:        p.Kind,
		Pages:       pages,
		PageStart:   p.PageStart,
		PageEnd:     p.PageEnd,
		Match:       p.MatchedBy,
		Score:       math.Round(p.Score*1e6) / 1e6,
		SourceURL:   p.SourceURL,
		SHA256:      p.SHA256,
		CharStart:   p.CharStart,
		CharEnd:     p.CharEnd,
		Text:        strings.Join(strings.Fields(p.Text), " "),
	}
}

// Render formats passages in one of the Format* styles. textChars cuts the text in the list
// and table formats; 0 keeps all of it. width is the list format's line width.
func Render(hits []Passage, format string, textChars int, width int) (string, error) {
	switch format {
	case FormatList:
		return formatList(hits, textChars, width), nil
	case FormatTable:
		return formatTable(hits), nil
	case FormatJSON:
		return formatJSON(hits)
	case FormatCSV:
		return formatCSV(hits)
	}
	return "", fmt.Errorf("unknown format %q", format)
}

// formatList is a Format-List style layout: one `Field : value` line per field, labels padded
// to the same width, and long text wrapped under its value.
func formatList(hits []Passage, textChars, width int) string {
	if len(hits) == 0 {
		return "No matching passages."
	}
	if width <= 0 {
		width = 100
	}
	blocks := make([]string, 0, len(hits))
	for _, p := range hits {
		rec := RecordOf(p)
		date := "-"
		if rec.MeetingDate != nil {
			date = *rec.MeetingDate
		}
		url := rec.SourceURL
		if p.Ext == "pdf" {
			url = fmt.Sprintf("%s#page=%d", rec.SourceURL, rec.PageStart)
		}
		fields := [][2]string{
			{"Government", rec.Government},
			{"Body", rec.Body},
			{"Date", date},
			{"Kind", rec.Kind},
			{"Pages", rec.Pages},
			{"Match", rec.Match},
			{"Score", fmt.Sprintf("%.4f", rec.Score)},
			{"Url", url},
			{"Sha256", fmt.Sprintf("%s chars %d-%d", prefix(rec.SHA256, 12), rec.CharStart, rec.CharEnd)},
			{"Text", snip(p.Text, textChars)},
		}
		labelWidth := 0
		for _, f := range fields {
			labelWidth = max(labelWidth, utf8.RuneCountInString(f[0]))
		}
		valueWidth := max(20, width-labelWidth-3)

		var lines []string
		for _, f := range fields {
			pieces := wrap(f[1], valueWidth)
			if len(pieces) == 0 {
				pieces = []string{""}
			}
			lines = append(lines, padRight(f[0], labelWidth)+" : "+pieces[0])
			for _, piece := range pieces[1:] {
				lines = append(lines, strings.Repeat(" ", labelWidth+3)+piece)
			}
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n\n")
}

// formatTable is an abbreviated table with one line per passage and a short snippet.
func formatTable(hits []Passage) string {
	if len(hits) == 0 {
		return "No matching passages."
	}
	header := []string{"Government", "Date", "Kind", "Score", "Pages", "Text"}
	rows := [][]string{header}
	for _, p := range hits {
		rec := RecordOf(p)
		date := "-"
		if rec.MeetingDate != nil {
			date = *rec.MeetingDate
		}
		rows = append(rows, []string{
			rec.Government, date, rec.Kind, fmt.Sprintf("%.4f", rec.Score), rec.Pages,
			snip(p.Text, tableSnippet),
		})
	}
	widths := make([]int, len(header)-1)
	for i := range widths {
		for _, row := range rows {
			widths[i] = max(widths[i], utf8.RuneCountInString(row[i]))
		}
	}
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		cells := make([]string, 0, len(header))
		for i := range widths {
			cells = append(cells, padRight(row[i], widths[i]))
		}
		cells = append(cells, row[len(row)-1])
		lines = append(lines, strings.TrimRight(strings.Join(cells, "  "), " "))
	}
	return strings.Join(lines, "\n")
}

func formatJSON(hits []Passage) (string, error) {
	recs := make([]Record, 0, len(hits))
	for _, p := range hits {
		recs = append(recs, RecordOf(p))
	}
	return jsonout.Indent(recs)
}

var csvHeader = []string{
	"government", "body", "meeting_date", "kind", "pages", "page_start", "page_end", "match",
	"score", "source_url", "sha256", "char_start", "char_end", "text",
}

func formatCSV(hits []Passage) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf) // "\n" line endings, as the Python writer is set to
	if err := w.Write(csvHeader); err != nil {
		return "", err
	}
	for _, p := range hits {
		r := RecordOf(p)
		date := ""
		if r.MeetingDate != nil {
			date = *r.MeetingDate
		}
		row := []string{
			r.Government, r.Body, date, r.Kind, r.Pages, strconv.Itoa(r.PageStart),
			strconv.Itoa(r.PageEnd), r.Match, strconv.FormatFloat(r.Score, 'f', -1, 64),
			r.SourceURL, r.SHA256, strconv.Itoa(r.CharStart), strconv.Itoa(r.CharEnd), r.Text,
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// snip collapses whitespace and cuts the text at a word boundary to at most limit characters.
// A limit of 0 keeps all of it.
func snip(text string, limit int) string {
	flat := strings.Join(strings.Fields(text), " ")
	runes := []rune(flat)
	if limit <= 0 || len(runes) <= limit {
		return flat
	}
	cut := string(runes[:limit])
	if i := strings.LastIndex(cut, " "); i >= 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "..."
}

// wrap breaks text at spaces into lines of at most width characters. A word longer than the
// width keeps its own line, as Python's textwrap does with break_long_words=False.
func wrap(text string, width int) []string {
	var lines []string
	current := ""
	for _, word := range strings.Fields(text) {
		switch {
		case current == "":
			current = word
		case utf8.RuneCountInString(current)+1+utf8.RuneCountInString(word) <= width:
			current += " " + word
		default:
			lines = append(lines, current)
			current = word
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func padRight(s string, width int) string {
	if n := utf8.RuneCountInString(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}
