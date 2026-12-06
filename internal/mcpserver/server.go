// Package mcpserver serves the published database to Model Context Protocol clients over stdio.
// It offers the read-only commands of ucr: search (the same as ask), report meetings and the
// governments registry. With Admin it also offers minutes_status and get_document.
//
// The server never writes, never downloads and never generates answers: every result is a
// passage or a record with its source. `ucr update` is not reachable from here. The database is
// opened for each call, so a database replaced with `ucr update` is picked up without a restart.
package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/dbfetch"
	"github.com/zippy1981/ucrecords-go/internal/governments"
	"github.com/zippy1981/ucrecords-go/internal/ollama"
	"github.com/zippy1981/ucrecords-go/internal/report"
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
	// ModelGiven is true when the model was named at startup. The small run is then not used as
	// a fallback, as the CLI does not use it when --model is given.
	ModelGiven bool
	SmallModel string
	Admin      bool
	// FetchURL is the published database. The server fetches it when the database is missing or in
	// an older schema, and update_database fetches it again. Empty turns fetching off.
	FetchURL  string
	UserAgent string
}

// updateCooldown is how soon after a download update_database downloads again, unless forced.
const updateCooldown = time.Hour

// modelCacheTTL is how long a check for the embedding model is trusted. A server that runs for
// hours should notice a model pulled after it started, so the answer is not kept for good.
const modelCacheTTL = 60 * time.Second

const instructions = "Public records of Union County, NJ. Results are passages and records with their " +
	"sources; they are not generated answers. Quote the citation with any passage. If a result " +
	"says the database is missing, tell the user to run `ucr update` in a terminal."

// service holds the configuration and the state shared by the tool calls.
type service struct {
	cfg Config

	// dbMu serialises fetching, so two calls do not download at once.
	dbMu sync.Mutex

	mu     sync.Mutex
	probes map[string]probe // by model name
}

// probe is the last answer about one model: "" when it is available, and when it was asked.
type probe struct {
	at     time.Time
	reason string
}

// New creates the server with its tools bound to cfg.
func New(cfg Config) *mcp.Server {
	svc := &service{cfg: cfg, probes: map[string]probe{}}
	server := mcp.NewServer(&mcp.Implementation{Name: "ucrecords", Version: cfg.Version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(server, &mcp.Tool{
		Name: "search_passages",
		Description: "Find passages relevant to a question, each citing its source page. The same as " +
			"ask. mode: hybrid (default; keyword when the embedding model is not installed, with a " +
			"notice), keyword, or vector. government: a sources.yaml id. kinds: agenda, minutes, " +
			"attachment, resolution, ordinance, video or other. since and until: meeting dates, YYYY-MM-DD.",
	}, svc.searchPassages)
	mcp.AddTool(server, &mcp.Tool{
		Name: "report_meetings",
		Description: "Agendas and minutes with their meeting date, posted date and the days between " +
			"them (negative when posted before the meeting). summary: one line per government instead. " +
			"government, since, until and missing_posted narrow the rows.",
	}, svc.reportMeetings)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_governments",
		Description: "The governments in the source registry, with platform and type. working_only: only those being collected.",
	}, svc.listGovernments)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_database",
		Description: "Download the published database again and replace the local copy. Refuses when the copy was downloaded in the last hour, unless force is true.",
	}, svc.updateDatabase)
	if cfg.Admin {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "minutes_status",
			Description: "Latest minutes on record per government: meeting date, when it was posted, and the days between them. posted_at is null where the source does not say.",
		}, svc.minutesStatus)
		mcp.AddTool(server, &mcp.Tool{
			Name:        "get_document",
			Description: "One document's full record, including every field collected for it. An empty object when no document has that sha256.",
		}, svc.getDocument)
	}
	return server
}

// open opens the database read-only and checks it is in the schema this tool reads. A missing
// database is an error that says how to get one: the server never downloads on its own.
// errOldSchema marks a database this tool cannot read.
var errOldSchema = errors.New("the database is in an older schema")

// open opens the database for one call. When it is missing or in an older schema and fetching is
// on, the published database is downloaded first. Concurrent calls wait for one download.
func (s *service) open() (*sql.DB, error) {
	db, err := s.openOnce()
	if err == nil || s.cfg.FetchURL == "" || !needsFetch(err) {
		return s.explain(err, db)
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	// Another call may have fetched it while this one waited.
	if db, err := s.openOnce(); err == nil || !needsFetch(err) {
		return s.explain(err, db)
	}
	if _, err := s.install(context.Background()); err != nil {
		return nil, err
	}
	db, err = s.openOnce()
	return s.explain(err, db)
}

// openOnce opens the database as it is on disk.
func (s *service) openOnce() (*sql.DB, error) {
	db, err := store.Open(s.cfg.DBPath)
	if err != nil {
		return nil, err
	}
	if err := store.RequireCurrentSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %w", errOldSchema, err)
	}
	return db, nil
}

// needsFetch reports whether the error is one a download can fix.
func needsFetch(err error) bool {
	return errors.Is(err, store.ErrNoDatabase) || errors.Is(err, errOldSchema)
}

// explain returns db, or the error with the way to fix it when fetching is off.
func (s *service) explain(err error, db *sql.DB) (*sql.DB, error) {
	if err == nil {
		return db, nil
	}
	if s.cfg.FetchURL == "" {
		if errors.Is(err, store.ErrNoDatabase) {
			return nil, fmt.Errorf("%w. Run `ucr update` in a terminal to download the published database, "+
				"or start the server with --db pointing at a database file", err)
		}
		return nil, fmt.Errorf("%w. Run `ucr update` in a terminal to replace it", err)
	}
	return nil, err
}

// install downloads the published database into place. Progress goes to stderr: on stdio, stdout
// carries the protocol.
func (s *service) install(ctx context.Context) (dbfetch.Result, error) {
	res, err := dbfetch.Install(ctx, s.cfg.FetchURL, s.cfg.DBPath, s.cfg.UserAgent, os.Stderr)
	if err != nil {
		return res, fmt.Errorf("fetch the published database: %w", err)
	}
	return res, nil
}

// UpdateInput is the input of update_database.
type UpdateInput struct {
	Force bool `json:"force,omitempty" jsonschema:"download even when the local copy was downloaded in the last hour"`
}

// UpdateResult is the result of update_database.
type UpdateResult struct {
	Updated  bool   `json:"updated"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256,omitempty"`
	SizeMB   int64  `json:"size_mb,omitempty"`
	Verified bool   `json:"checksum_verified"`
	Message  string `json:"message"`
}

// updateDatabase downloads the published database again. It is a write to the local data folder
// only; the published site is read.
func (s *service) updateDatabase(ctx context.Context, _ *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, UpdateResult, error) {
	var res UpdateResult
	if s.cfg.FetchURL == "" {
		return nil, res, errors.New("fetching is turned off for this server (ucr mcp --no-fetch)")
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	res.Path = s.cfg.DBPath
	if fi, err := os.Stat(s.cfg.DBPath); err == nil && !in.Force && time.Since(fi.ModTime()) < updateCooldown {
		res.Message = "the local database was downloaded in the last hour; pass force to download it again"
		return nil, res, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, res, err
	}
	fetched, err := s.install(ctx)
	if err != nil {
		return nil, res, err
	}
	res.Updated = true
	res.SHA256 = fetched.SHA256
	res.SizeMB = fetched.Size >> 20
	res.Verified = fetched.Verified
	res.Message = "database updated"
	return nil, res, nil
}

// modelProblem returns why the embedding model cannot be used, or "" when it can. The answer is
// cached for modelCacheTTL.
func (s *service) modelProblem(ctx context.Context, model string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.probes[model]; ok && time.Since(p.at) < modelCacheTTL {
		return p.reason
	}
	reason := ollama.ModelReason(ctx, s.cfg.OllamaURL, model)
	s.probes[model] = probe{at: time.Now(), reason: reason}
	return reason
}

// SearchInput is the input of search_passages.
type SearchInput struct {
	Question   string   `json:"question" jsonschema:"the question or the words to find"`
	Mode       string   `json:"mode,omitempty" jsonschema:"hybrid (default), keyword or vector"`
	Government *string  `json:"government,omitempty" jsonschema:"a government id or name, such as cranford, or several separated by commas; any case or accent"`
	Kinds      []string `json:"kinds,omitempty" jsonschema:"only these document kinds"`
	Since      *string  `json:"since,omitempty" jsonschema:"meeting date on or after, YYYY-MM-DD"`
	Until      *string  `json:"until,omitempty" jsonschema:"meeting date on or before, YYYY-MM-DD"`
	Limit      int      `json:"limit,omitempty" jsonschema:"passages to return, 1 to 25 (default 5)"`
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

// SearchResult is what search_passages returns. Notice is set when the mode was changed.
type SearchResult struct {
	ModeUsed string    `json:"mode_used"`
	Notice   *string   `json:"notice"`
	Passages []Passage `json:"passages"`
}

func (s *service) searchPassages(ctx context.Context, _ *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, SearchResult, error) {
	var res SearchResult
	mode := in.Mode
	explicit := mode != ""
	if !explicit {
		mode = search.ModeHybrid
	}
	if mode != search.ModeKeyword && mode != search.ModeVector && mode != search.ModeHybrid {
		return nil, res, fmt.Errorf("mode must be keyword, vector or hybrid, not %q", mode)
	}
	filters := search.Filters{Kinds: in.Kinds}
	var governmentInput string
	if in.Government != nil {
		governmentInput = *in.Government
	}
	for _, k := range in.Kinds {
		if !search.IsDocumentKind(k) {
			return nil, res, fmt.Errorf("unknown kind %q (%s)", k, strings.Join(search.DocumentKinds, ", "))
		}
	}
	if in.Since != nil {
		if err := validDate(*in.Since); err != nil {
			return nil, res, fmt.Errorf("since: %w", err)
		}
		filters.Since = *in.Since
	}
	if in.Until != nil {
		if err := validDate(*in.Until); err != nil {
			return nil, res, fmt.Errorf("until: %w", err)
		}
		filters.Until = *in.Until
	}
	limit := in.Limit
	if limit == 0 {
		limit = 5
	}
	limit = max(1, min(limit, 25))

	db, err := s.open()
	if err != nil {
		return nil, res, err
	}
	defer db.Close()

	model := s.cfg.Model
	if mode != search.ModeKeyword {
		if problem := s.modelProblem(ctx, model); problem != "" {
			switch {
			case explicit:
				return nil, res, fmt.Errorf("no embedding model found: %s", problem)
			case !s.cfg.ModelGiven && store.HasEmbeddingRun(db, s.cfg.SmallModel) &&
				s.modelProblem(ctx, s.cfg.SmallModel) == "":
				// The default model is missing, the database has the small run, and its model answers.
				notice := fmt.Sprintf("default model not available (%s); using the small run %s", problem, s.cfg.SmallModel)
				res.Notice = &notice
				model = s.cfg.SmallModel
			default:
				// Hybrid was the default: say so and run keyword search, as the CLI does.
				notice := "no embedding model found: " + problem + "; reverting to keyword search"
				res.Notice = &notice
				mode = search.ModeKeyword
			}
		}
	}

	opts := search.Options{Mode: mode, Model: model, Filters: filters, Limit: limit}
	if mode != search.ModeKeyword {
		vec, err := ollama.New(s.cfg.OllamaURL, model).EmbedQuery(ctx, in.Question)
		if err != nil {
			return nil, res, err
		}
		opts.QueryVec = vec
	}

	if opts.Filters.Governments, err = store.ResolveGovernments(db, governmentInput); err != nil {
		return nil, res, err
	}
	hits, err := search.Passages(db, in.Question, opts)
	if err != nil {
		return nil, res, err
	}
	res.ModeUsed = mode
	res.Passages = make([]Passage, 0, len(hits))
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
		res.Passages = append(res.Passages, p)
	}
	return nil, res, nil
}

func validDate(s string) error {
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return fmt.Errorf("%q is not a date in YYYY-MM-DD form", s)
	}
	return nil
}

// ReportInput is the input of report_meetings.
type ReportInput struct {
	Government    *string `json:"government,omitempty" jsonschema:"a government id or name, or several separated by commas; any case or accent"`
	Since         *string `json:"since,omitempty" jsonschema:"meeting date on or after, YYYY-MM-DD"`
	Until         *string `json:"until,omitempty" jsonschema:"meeting date on or before, YYYY-MM-DD"`
	MissingPosted bool    `json:"missing_posted,omitempty" jsonschema:"only documents with no posted date"`
	Summary       bool    `json:"summary,omitempty" jsonschema:"one line per government instead of rows"`
}

// ReportResult holds the rows, or the per-government summary when summary was asked for.
type ReportResult struct {
	Rows    []report.Row     `json:"rows,omitempty"`
	Summary []report.Summary `json:"summary,omitempty"`
}

func (s *service) reportMeetings(_ context.Context, _ *mcp.CallToolRequest, in ReportInput) (*mcp.CallToolResult, ReportResult, error) {
	var res ReportResult
	f := report.Filter{MissingPosted: in.MissingPosted}
	var governmentInput string
	if in.Government != nil {
		governmentInput = *in.Government
	}
	if in.Since != nil {
		f.Since = *in.Since
	}
	if in.Until != nil {
		f.Until = *in.Until
	}
	db, err := s.open()
	if err != nil {
		return nil, res, err
	}
	defer db.Close()
	if f.Governments, err = store.ResolveGovernments(db, governmentInput); err != nil {
		return nil, res, err
	}
	rows, err := report.Meetings(db, f)
	if err != nil {
		return nil, res, err
	}
	if in.Summary {
		res.Summary = report.Summarize(rows)
		if res.Summary == nil {
			res.Summary = []report.Summary{}
		}
		return nil, res, nil
	}
	res.Rows = rows
	return nil, res, nil
}

// Government is one entry of the source registry.
type Government struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Platform string `json:"platform"`
	Status   string `json:"status"`
}

// GovernmentsInput is the input of list_governments.
type GovernmentsInput struct {
	WorkingOnly bool `json:"working_only,omitempty" jsonschema:"only governments with status working"`
}

// GovernmentList is the result of list_governments. The tool's output schema must be an object, as
// the MCP clients require, so the list is wrapped.
type GovernmentList struct {
	Governments []Government `json:"governments"`
}

func (s *service) listGovernments(_ context.Context, _ *mcp.CallToolRequest, in GovernmentsInput) (*mcp.CallToolResult, GovernmentList, error) {
	all, err := governments.Load(s.cfg.SourcesPath)
	if err != nil {
		return nil, GovernmentList{}, err
	}
	if in.WorkingOnly {
		all = governments.Working(all)
	}
	out := make([]Government, 0, len(all))
	for _, g := range all {
		out = append(out, Government{ID: g.ID, Name: g.Name, Type: g.Type, Platform: g.Platform, Status: g.Status})
	}
	return nil, GovernmentList{Governments: out}, nil
}

type statusInput struct {
	Government *string `json:"government,omitempty" jsonschema:"a government id or name, or several separated by commas; default all governments"`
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

// MinutesList is the result of minutes_status, wrapped for the same reason as GovernmentList.
type MinutesList struct {
	Minutes []MinutesStatus `json:"minutes"`
}

func (s *service) minutesStatus(_ context.Context, _ *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, MinutesList, error) {
	db, err := s.open()
	if err != nil {
		return nil, MinutesList{}, err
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
		slugs, err := store.ResolveGovernments(db, *in.Government)
		if err != nil {
			return nil, MinutesList{}, err
		}
		marks := make([]string, len(slugs))
		for i, slug := range slugs {
			marks[i] = "?"
			args = append(args, slug)
		}
		sqlText += " AND d.government_id IN (" + strings.Join(marks, ",") + ")"
	}
	rows, err := db.Query(sqlText+" ORDER BY d.government_id", args...)
	if err != nil {
		return nil, MinutesList{}, err
	}
	defer rows.Close()

	out := []MinutesStatus{}
	for rows.Next() {
		var gov, meeting, sha, url, title, posted sql.NullString
		if err := rows.Scan(&gov, &meeting, &posted, &sha, &url, &title); err != nil {
			return nil, MinutesList{}, err
		}
		st := MinutesStatus{
			GovernmentID:      gov.String,
			LatestMeetingDate: meeting.String,
			SHA256:            sha.String,
			SourceURL:         url.String,
			Title:             title.String,
		}
		if posted.Valid {
			p := posted.String
			st.PostedAt = &p
		}
		st.DaysToPost = daysBetween(meeting.String, posted.String)
		out = append(out, st)
	}
	return nil, MinutesList{Minutes: out}, rows.Err()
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

func (s *service) getDocument(_ context.Context, _ *mcp.CallToolRequest, in documentInput) (*mcp.CallToolResult, map[string]any, error) {
	db, err := s.open()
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
