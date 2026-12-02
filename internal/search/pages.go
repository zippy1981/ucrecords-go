package search

import (
	"database/sql"
	"fmt"
)

// PageHit is one page that matched a full-text query over the page text.
type PageHit struct {
	Government  string
	Body        string
	Kind        string
	MeetingDate sql.NullString
	SourceURL   string
	Ext         string
	SHA256      string
	PageNo      int
	Snippet     string
}

// Citation links to the page in the source file and gives the content address.
func (h PageHit) Citation() string {
	anchor := ""
	if h.Ext == "pdf" {
		anchor = fmt.Sprintf("#page=%d", h.PageNo)
	}
	return fmt.Sprintf("%s%s (sha256:%s, p.%d)", h.SourceURL, anchor, prefix(h.SHA256, 12), h.PageNo)
}

// Pages searches the page text with FTS5. The query is passed to MATCH as written, so FTS5
// syntax (phrases in quotes, AND, OR, prefix*) works, as in the Python `ucrecords search`.
func Pages(db *sql.DB, query string, government string, limit int) ([]PageHit, error) {
	if limit <= 0 {
		limit = 10
	}
	sqlText := `
		SELECT d.government_id, d.body, d.kind, d.meeting_date, d.source_url, d.ext, d.sha256,
		       p.page_no,
		       snippet(pages_fts, 0, '[', ']', ' … ', 16)
		FROM pages_fts
		JOIN pages p ON p.rowid = pages_fts.rowid
		JOIN documents d ON d.sha256 = p.document_sha256
		WHERE pages_fts MATCH ?`
	args := []any{query}
	if government != "" {
		sqlText += " AND d.government_id = ?"
		args = append(args, government)
	}
	sqlText += " ORDER BY bm25(pages_fts) LIMIT ?"
	args = append(args, limit)

	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, fmt.Errorf("page search: %w", err)
	}
	defer rows.Close()

	var out []PageHit
	for rows.Next() {
		var h PageHit
		if err := rows.Scan(&h.Government, &h.Body, &h.Kind, &h.MeetingDate, &h.SourceURL,
			&h.Ext, &h.SHA256, &h.PageNo, &h.Snippet); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
