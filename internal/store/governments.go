package store

import (
	"database/sql"
	"fmt"
)

// StatusWorking is the status of a government the pipeline collects by default.
const StatusWorking = "working"

// Government is one row of the governments table, with its lookup values as names.
type Government struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Platform string `json:"platform"`
	Status   string `json:"status"`
	IndexURL string `json:"index_url"`
	Verify   bool   `json:"verify"`
	Notes    string `json:"notes"`
}

// Governments lists the governments in the database, by id. With workingOnly, only those whose
// status is working.
func Governments(db *sql.DB, workingOnly bool) ([]Government, error) {
	query := `SELECT g.slug, g.name, t.name, p.name, g.status, COALESCE(g.index_url, ''), g.verify, COALESCE(g.notes, '')
		FROM governments g
		JOIN government_type t ON t.id = g.government_type_id
		JOIN platform p ON p.id = g.platform_id`
	var args []any
	if workingOnly {
		query += ` WHERE g.status = ?`
		args = append(args, StatusWorking)
	}
	query += ` ORDER BY g.slug`
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list governments: %w", err)
	}
	defer rows.Close()
	var out []Government
	for rows.Next() {
		var g Government
		if err := rows.Scan(&g.ID, &g.Name, &g.Type, &g.Platform, &g.Status, &g.IndexURL, &g.Verify, &g.Notes); err != nil {
			return nil, fmt.Errorf("list governments: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list governments: %w", err)
	}
	return out, nil
}
