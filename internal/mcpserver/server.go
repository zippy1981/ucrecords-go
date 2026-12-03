// Package mcpserver serves the published database to Model Context Protocol clients over stdio.
// It mirrors the read-only tools of `ucrecords mcp` in union-county-records: the default tools
// search_passages and list_governments, and with Admin the reads minutes_status and get_document.
//
// The server never writes. It never generates answers: every result is a passage or a record with
// its source. The database is opened for each call, so a `ucr update` is picked up without a
// restart.
package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/governments"
	"github.com/zippy1981/ucrecords-go/internal/ollama"
	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

// Config says where the data is and which tools to offer.
type Config struct {
	Version     string
	DBPath      string
	SourcesPath string
	OllamaURL   string
	Model       string
	Admin       bool
}

const instructions = "Public records of Union County, NJ. Results are passages and records with their " +
	"sources; they are not generated answers. Quote the citation with any passage."

// New creates the server with its tools bound to cfg.
func New(cfg Config) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "ucrecords", Version: cfg.Version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(server, &mcp.Tool{
		Name: "search_passages",
		Description: "Find passages relevant to a question. Each result cites its source page. " +
			"mode: keyword (default, no model needed), vector or hybrid (need the local Ollama " +
			"embedding model). government: a sources.yaml id, such as cranford.",
	}, cfg.searchPassages)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_governments",
		Description: "The governments in the source registry, with platform and type.",
	}, cfg.listGovernments)
	if cfg.Admin {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "minutes_status",
			Description: "Latest minutes on record per government: meeting date, when it was posted, and the days between them. posted_at is null where the source does not say.",
		}, cfg.minutesStatus)
		mcp.AddTool(server, &mcp.Tool{
			Name:        "get_document",
			Description: "One document's full record, including every field collected for it. An empty object when no document has that sha256.",
		}, cfg.getDocument)
	}
	return server
}

type searchInput struct {
	Question   string  `json:"question" jsonschema:"the question or the words to find"`
	Mode       string  `json:"mode,omitempty" jsonschema:"keyword (default), vector or hybrid"`
	Government *string `json:"government,omitempty" jsonschema:"a sources.yaml id, such as cranford"`
	Limit      int     `json:"limit,omitempty" jsonschema:"passages to return, 1 to 25 (default 5)"`
}

// Passage is one search result, with the same field names as the Python server.
type Passage struct {
	GovernmentID string  `json:"government_id"`
	Body         string  `json:"body"`
	Kind         string  `json:"kind"`
	MeetingDate  *string `json:"meeting_date"`
	Text         string  `json:"text"`
	Citation     string  `json:"citation"`
	SourceURL    string  `json:"source_url"`
	SHA256       string  `json:"sha256"`
	PageStart    int     `json:"page_start"`
	PageEnd      int     `json:"page_end"`
	MatchedBy    string  `json:"matched_by"`
}

func (c Config) searchPassages(ctx context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, []Passage, error) {
	mode := in.Mode
	if mode == "" {
		mode = search.ModeKeyword
	}
	if mode != search.ModeKeyword && mode != search.ModeVector && mode != search.ModeHybrid {
		return nil, nil, fmt.Errorf("mode must be one of keyword, vector, hybrid")
	}
	limit := in.Limit
	if limit == 0 {
		limit = 5
	}
	limit = max(1, min(limit, 25))

	opts := search.Options{Mode: mode, Model: c.Model, Limit: limit}
	if in.Government != nil {
		opts.Filters.Government = *in.Government
	}
	if mode != search.ModeKeyword {
		vec, err := ollama.New(c.OllamaURL, c.Model).EmbedQuery(ctx, in.Question)
		if err != nil {
			return nil, nil, err
		}
		opts.QueryVec = vec
	}

	db, err := c.open()
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	hits, err := search.Passages(db, in.Question, opts)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Passage, 0, len(hits))
	for _, h := range hits {
		p := Passage{
			GovernmentID: h.Government,
			Body:         h.Body,
			Kind:         h.Kind,
			Text:         h.Text,
			Citation:     h.Citation(),
			SourceURL:    h.SourceURL,
			SHA256:       h.SHA256,
			PageStart:    h.PageStart,
			PageEnd:      h.PageEnd,
			MatchedBy:    h.MatchedBy,
		}
		if h.MeetingDate.Valid {
			d := h.MeetingDate.String
			p.MeetingDate = &d
		}
		out = append(out, p)
	}
	return nil, out, nil
}

// Government is one entry of the source registry.
type Government struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Platform string `json:"platform"`
}

type emptyInput struct{}

func (c Config) listGovernments(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, []Government, error) {
	all, err := governments.Load(c.SourcesPath)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Government, 0, len(all))
	for _, g := range all {
		out = append(out, Government{ID: g.ID, Name: g.Name, Type: g.Type, Platform: g.Platform})
	}
	return nil, out, nil
}

type statusInput struct {
	Government *string `json:"government,omitempty" jsonschema:"a sources.yaml id; default all governments"`
}

// MinutesStatus is the latest minutes on record for one government.
type MinutesStatus struct {
	GovernmentID      string  `json:"government_id"`
	LatestMeetingDate string  `json:"latest_meeting_date"`
	PostedAt          *string `json:"posted_at"`
	DaysToPost        *int    `json:"days_to_post"`
	SHA256            string  `json:"sha256"`
	SourceURL         string  `json:"source_url"`
	Title             string  `json:"title"`
}

func (c Config) minutesStatus(_ context.Context, _ *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, []MinutesStatus, error) {
	db, err := c.open()
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	sqlText := `
		SELECT d.government_id, d.meeting_date, d.posted_at, d.sha256, d.source_url, d.title
		FROM document_info d
		WHERE d.kind = 'minutes' AND d.meeting_date = (
			SELECT MAX(d2.meeting_date) FROM document_info d2
			WHERE d2.kind = 'minutes' AND d2.government_id = d.government_id)`
	var args []any
	if in.Government != nil && *in.Government != "" {
		sqlText += " AND d.government_id = ?"
		args = append(args, *in.Government)
	}
	rows, err := db.Query(sqlText+" ORDER BY d.government_id", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	out := []MinutesStatus{}
	for rows.Next() {
		var gov, meeting, sha, url, title sql.NullString
		var posted sql.NullString
		if err := rows.Scan(&gov, &meeting, &posted, &sha, &url, &title); err != nil {
			return nil, nil, err
		}
		s := MinutesStatus{
			GovernmentID:      gov.String,
			LatestMeetingDate: meeting.String,
			SHA256:            sha.String,
			SourceURL:         url.String,
			Title:             title.String,
		}
		if posted.Valid {
			p := posted.String
			s.PostedAt = &p
		}
		s.DaysToPost = daysBetween(meeting.String, posted.String)
		out = append(out, s)
	}
	return nil, out, rows.Err()
}

// daysBetween is the number of days from the meeting to the posting, or nil when either is unknown.
func daysBetween(meeting, posted string) *int {
	if meeting == "" || posted == "" {
		return nil
	}
	m, err := time.Parse("2006-01-02", meeting)
	if err != nil {
		return nil
	}
	p, err := time.Parse("2006-01-02", posted[:min(len(posted), 10)])
	if err != nil {
		return nil
	}
	days := int(p.Sub(m).Hours() / 24)
	return &days
}

type documentInput struct {
	SHA256 string `json:"sha256" jsonschema:"the document's content address"`
}

func (c Config) getDocument(_ context.Context, _ *mcp.CallToolRequest, in documentInput) (*mcp.CallToolResult, map[string]any, error) {
	db, err := c.open()
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	rows, err := db.Query(`SELECT * FROM document_info WHERE sha256 = ?`, in.SHA256)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, nil, rows.Err()
	}
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, nil, err
	}
	record := make(map[string]any, len(cols))
	for i, col := range cols {
		v := values[i]
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		record[col] = v
	}
	if raw, ok := record["source_json"].(string); ok && raw != "" {
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
			record["source_json"] = parsed
		}
	}
	return nil, record, nil
}

// open opens the database read-only and checks it is in the schema this tool reads.
func (c Config) open() (*sql.DB, error) {
	db, err := store.Open(c.DBPath)
	if err != nil {
		return nil, err
	}
	if err := store.RequireCurrentSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
