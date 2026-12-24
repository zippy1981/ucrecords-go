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
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/dbfetch"
	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/report"
	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

// Config says where the data is and which tools to offer.
type Config struct {
	Version string
	DBPath  string
	// Embed says how a question is embedded: with the ucr-embed helper or an Ollama server.
	Embed embed.Config
	Model string
	// ModelGiven is true when the model was named at startup. The small run is then not used as
	// a fallback, as the CLI does not use it when --model is given.
	ModelGiven bool
	SmallModel string
	Admin      bool
	// FetchURL is the published database. The server fetches it when the database is missing or in
	// an older schema, and update_database fetches it again. Empty turns fetching off.
	FetchURL string
	// ModelSource is the ucr-embed helper's model file. The server fetches it when a search needs it.
	// An empty URL turns that off.
	ModelSource embed.ModelSource
	UserAgent   string
	// WholeDocument makes keyword search rank whole pages (search.Options.WholeDocument).
	WholeDocument bool
}

// modelCacheTTL is how long a check for the embedding model is trusted. A server that runs for
// hours should notice a model pulled after it started, so the answer is not kept for good.
const modelCacheTTL = 60 * time.Second

const instructions = "Public records of Union County, NJ. Results are passages and records with their " +
	"sources; they are not generated answers. Quote the citation with any passage. If a result " +
	"says the database is missing, tell the user to run `ucr update` in a terminal."

// service holds the configuration and the state shared by the tool calls.
type service struct {
	cfg Config

	// fetch tracks the background download of the published database.
	fetch fetchState

	// modelFetch tracks the background download of the helper's model file.
	modelFetch modelFetch

	// dbLock keeps a download from swapping the database file while a call has it open. Calls hold
	// the read side from open until release; the download holds the write side for the swap only.
	dbLock sync.RWMutex

	mu     sync.Mutex
	probes map[string]probe // by model name
}

// probe is the last answer about one model: "" when it is available, and when it was asked.
type probe struct {
	at     time.Time
	reason string
}

// newService returns the state the tools share, bound to cfg.
func newService(cfg Config) *service {
	return &service{cfg: cfg, probes: map[string]probe{}}
}

// New creates the server with its tools bound to cfg.
func New(cfg Config) *mcp.Server {
	svc := newService(cfg)
	if cfg.FetchURL != "" {
		// Start the download now, when the database is missing or in an older schema, so the first
		// tool call does not wait for it.
		if _, release, err := svc.openOnce(); err == nil {
			release()
		} else if needsFetch(err) {
			svc.startFetch(false)
		}
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "ucrecords", Version: cfg.Version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(server, &mcp.Tool{
		Name: "search_passages",
		Description: "Find passages relevant to a question, each citing its source page. The same as " +
			"ask. mode: hybrid (default; keyword when the embedding model is not installed, with a " +
			"notice), keyword, or vector. government: a government id from list_governments. kinds: agenda, minutes, " +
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

// fetchRetryWait is how long a failed or unusable download waits before the next attempt, so a
// broken download is not repeated on every call.
const fetchRetryWait = 10 * time.Minute

// updateCooldown is how soon after a download update_database downloads again, unless forced.
const updateCooldown = time.Hour

// fetchState is the state of the background download. Tool calls read it and never wait for it.
type fetchState struct {
	mu         sync.Mutex
	running    bool
	progress   string    // the last progress line, while running
	finishedAt time.Time // when the last download ended, success or not
	err        error     // the last download's error, nil on success
	result     dbfetch.Result
}

// progressLine keeps the last non-empty line written to it as the download's progress.
type progressLine struct{ st *fetchState }

func (p progressLine) Write(b []byte) (int, error) {
	if line := strings.TrimSpace(string(b)); line != "" {
		p.st.mu.Lock()
		p.st.progress = line
		p.st.mu.Unlock()
	}
	return len(b), nil
}

// startFetch starts a download in the background. It does nothing while one is running. Unless
// force is true, it does not start again within fetchRetryWait of the last one ending. It reports
// whether it started one.
func (s *service) startFetch(force bool) bool {
	st := &s.fetch
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running {
		return false
	}
	if !force && !st.finishedAt.IsZero() && time.Since(st.finishedAt) < fetchRetryWait {
		return false
	}
	st.running = true
	st.progress = "starting"
	go func() {
		log := io.MultiWriter(os.Stderr, progressLine{st})
		res, err := dbfetch.InstallWithLock(context.Background(), s.cfg.FetchURL, s.cfg.DBPath, s.cfg.UserAgent, log, &s.dbLock)
		st.mu.Lock()
		defer st.mu.Unlock()
		st.running = false
		st.progress = ""
		st.finishedAt = time.Now()
		st.err = err
		st.result = res
		if err != nil {
			st.err = fmt.Errorf("fetch the published database: %w", err)
		}
	}()
	return true
}

// open opens the database for one call. When it is missing or in an older schema and fetching is
// on, it starts the download in the background and says so, instead of making the call wait. The
// caller calls release when it is done with the database, in place of db.Close.
func (s *service) open() (db *sql.DB, release func(), err error) {
	db, release, err = s.openOnce()
	if err == nil {
		return db, release, nil
	}
	if s.cfg.FetchURL == "" || !needsFetch(err) {
		return nil, nil, s.explain(err)
	}
	s.startFetch(false)
	st := &s.fetch
	st.mu.Lock()
	running, progress, fetchErr := st.running, st.progress, st.err
	st.mu.Unlock()
	switch {
	case running:
		return nil, nil, fmt.Errorf("the published database is downloading (%s). Try the call again in a few minutes; "+
			"the download continues in the background", progress)
	case fetchErr != nil:
		return nil, nil, fmt.Errorf("%w. Run `ucr update` in a terminal to try the download again", fetchErr)
	}
	// The download finished while this call was starting.
	db, release, err = s.openOnce()
	if err != nil {
		return nil, nil, s.explain(err)
	}
	return db, release, nil
}

// openOnce opens the database as it is on disk. It holds the read side of dbLock until release is
// called, so a download does not swap the file while this handle has it open: Windows refuses to
// rename an open file.
func (s *service) openOnce() (*sql.DB, func(), error) {
	s.dbLock.RLock()
	db, err := store.Open(s.cfg.DBPath)
	if err != nil {
		s.dbLock.RUnlock()
		return nil, nil, err
	}
	if err := store.RequireCurrentSchema(db); err != nil {
		db.Close()
		s.dbLock.RUnlock()
		return nil, nil, fmt.Errorf("%w: %w", errOldSchema, err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			db.Close()
			s.dbLock.RUnlock()
		})
	}
	return db, release, nil
}

// needsFetch reports whether the error is one a download can fix.
func needsFetch(err error) bool {
	return errors.Is(err, store.ErrNoDatabase) || errors.Is(err, errOldSchema)
}

// explain returns the error with the way to fix it when fetching is off.
func (s *service) explain(err error) error {
	if s.cfg.FetchURL == "" {
		if errors.Is(err, store.ErrNoDatabase) {
			return fmt.Errorf("%w. Run `ucr update` in a terminal to download the published database, "+
				"or start the server with --db pointing at a database file", err)
		}
		return fmt.Errorf("%w. Run `ucr update` in a terminal to replace it", err)
	}
	return err
}

// UpdateInput is the input of update_database.
type UpdateInput struct {
	Force bool `json:"force,omitempty" jsonschema:"download even when the local copy was downloaded in the last hour"`
}

// UpdateResult is the result of update_database. A download runs in the background, so the result
// reports where it is; call again to see the progress or the outcome.
type UpdateResult struct {
	// Status is one of: downloading, updated, current (downloaded within the cooldown), failed, off.
	Status   string `json:"status"`
	Message  string `json:"message"`
	Progress string `json:"progress,omitempty"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256,omitempty"`
	SizeMB   int64  `json:"size_mb,omitempty"`
	Verified bool   `json:"checksum_verified"`
}

// updateDatabase starts a download of the published database in the background, or reports the
// progress of one already running. It writes only the local data folder.
func (s *service) updateDatabase(_ context.Context, _ *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, UpdateResult, error) {
	res := UpdateResult{Path: s.cfg.DBPath}
	if s.cfg.FetchURL == "" {
		res.Status = "off"
		res.Message = "fetching is turned off for this server (ucr mcp --no-fetch)"
		return nil, res, nil
	}
	st := &s.fetch
	st.mu.Lock()
	running := st.running
	st.mu.Unlock()
	if running {
		s.fillStatus(&res, "a download is already running")
		return nil, res, nil
	}
	// A download that ended recently is reported first, so its outcome is seen.
	st.mu.Lock()
	recent := !st.finishedAt.IsZero() && time.Since(st.finishedAt) < fetchRetryWait
	st.mu.Unlock()
	if recent && !in.Force {
		s.fillStatus(&res, "")
		return nil, res, nil
	}
	if fi, err := os.Stat(s.cfg.DBPath); err == nil && !in.Force && time.Since(fi.ModTime()) < updateCooldown {
		s.fillStatus(&res, "the local database was downloaded in the last hour; pass force to download it again")
		res.Status = "current"
		return nil, res, nil
	}
	if s.startFetch(in.Force) {
		s.fillStatus(&res, "download started; it runs in the background. Call update_database again to see its progress")
		return nil, res, nil
	}
	s.fillStatus(&res, "no download started: the last one ended recently; pass force to try again now")
	return nil, res, nil
}

// fillStatus sets the status fields of res from the background download, and message as the note.
func (s *service) fillStatus(res *UpdateResult, message string) {
	st := &s.fetch
	st.mu.Lock()
	defer st.mu.Unlock()
	res.Message = message
	switch {
	case st.running:
		res.Status = "downloading"
		res.Progress = st.progress
	case st.err != nil:
		res.Status = "failed"
		res.Message = st.err.Error()
	case !st.finishedAt.IsZero():
		res.Status = "updated"
		res.SHA256 = st.result.SHA256
		res.SizeMB = st.result.Size >> 20
		res.Verified = st.result.Verified
		res.Message = "database updated"
	default:
		res.Status = "not_started"
	}
}

// modelProblem returns why the embedding model cannot be used, or "" when it can. The answer is
// cached for modelCacheTTL.
//
// The helper is not cached: checking it is a look at two files, and its model file can arrive at
// any time.
func (s *service) modelProblem(ctx context.Context, model string) string {
	if s.cfg.Embed.HelperReady(model) {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.probes[model]; ok && time.Since(p.at) < modelCacheTTL {
		return p.reason
	}
	reason := s.cfg.Embed.ModelReason(ctx, model)
	s.probes[model] = probe{at: time.Now(), reason: reason}
	return reason
}

// maxPassages is the most passages one search returns. The website lists up to this many.
const maxPassages = 100

// SearchInput is the input of search_passages.
type SearchInput struct {
	Question   string   `json:"question" jsonschema:"the question or the words to find"`
	Mode       string   `json:"mode,omitempty" jsonschema:"hybrid (default), keyword or vector"`
	Government *string  `json:"government,omitempty" jsonschema:"a government id or name, such as cranford, or several separated by commas; any case or accent"`
	Kinds      []string `json:"kinds,omitempty" jsonschema:"only these document kinds"`
	Since      *string  `json:"since,omitempty" jsonschema:"meeting date on or after, YYYY-MM-DD"`
	Until      *string  `json:"until,omitempty" jsonschema:"meeting date on or before, YYYY-MM-DD"`
	Limit      int      `json:"limit,omitempty" jsonschema:"passages to return, 1 to 100 (default 5)"`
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
	limit = max(1, min(limit, maxPassages))

	db, release, err := s.open()
	if err != nil {
		return nil, res, err
	}
	defer release()

	model := s.cfg.Model
	if mode != search.ModeKeyword {
		if problem := s.modelProblem(ctx, model); problem != "" {
			if state := s.fetchModel(db, model); state != "" {
				problem = state
			}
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

	opts := search.Options{
		Mode: mode, Model: model, Filters: filters, Limit: limit,
		WholeDocument: s.cfg.WholeDocument,
	}
	if mode != search.ModeKeyword {
		vec, err := s.cfg.Embed.Query(ctx, model, in.Question)
		switch {
		case err == nil:
			opts.QueryVec = vec
		case explicit || ctx.Err() != nil:
			return nil, res, err
		default:
			// Hybrid was the default, not a request: keyword results are better than none.
			notice := fmt.Sprintf("could not embed the question: %v; reverting to keyword search", err)
			res.Notice = &notice
			mode, opts.Mode = search.ModeKeyword, search.ModeKeyword
		}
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
	db, release, err := s.open()
	if err != nil {
		return nil, res, err
	}
	defer release()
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
	db, release, err := s.open()
	if err != nil {
		return nil, GovernmentList{}, err
	}
	defer release()
	all, err := store.Governments(db, in.WorkingOnly)
	if err != nil {
		return nil, GovernmentList{}, err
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
	db, release, err := s.open()
	if err != nil {
		return nil, MinutesList{}, err
	}
	defer release()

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
	db, release, err := s.open()
	if err != nil {
		return nil, nil, err
	}
	defer release()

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
