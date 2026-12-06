package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

const sources = "../governments/testdata/sources.yaml"

// connect runs a server with cfg and returns a client session to it.
func connect(t *testing.T, cfg Config) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	go func() { _ = New(cfg).Run(ctx, serverT) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// call runs a tool and decodes its structured result into out.
func call(t *testing.T, s *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s result: %v\n%s", name, err, raw)
		}
	}
	return res
}

// errorText is the text of a tool error.
func errorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// ollama starts a server that lists installed models and embeds with a fixed vector.
func fakeOllama(t *testing.T, installed ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			var models []map[string]string
			for _, n := range installed {
				models = append(models, map[string]string{"name": n})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
		case "/api/embed":
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{1, 0, 0}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func TestDefaultToolsAreTheReadOnlyOnes(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	got := strings.Join(toolNames(t, s), ",")
	if got != "list_governments,report_meetings,search_passages,update_database" {
		t.Errorf("tools = %s", got)
	}
}

func TestAdminAddsTheAdminReadsAndNeverAnUpdate(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, Admin: true})
	got := strings.Join(toolNames(t, s), ",")
	if got != "get_document,list_governments,minutes_status,report_meetings,search_passages,update_database" {
		t.Errorf("admin tools = %s", got)
	}
	// update_database is the only tool that writes, and it writes only the published copy.
	for _, name := range toolNames(t, s) {
		if (strings.Contains(name, "update") || strings.Contains(name, "download")) && name != "update_database" {
			t.Errorf("tool %s can change the database", name)
		}
	}
}

// serveFile serves the bytes of path over HTTP and counts the requests.
func serveFile(t *testing.T, path string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// waitFor polls cond until it is true, or fails the test.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// status calls update_database and returns its result.
func status(t *testing.T, s *mcp.ClientSession, force bool) UpdateResult {
	t.Helper()
	var res UpdateResult
	call(t, s, "update_database", map[string]any{"force": force}, &res)
	return res
}

func TestMissingDatabaseIsFetchedInTheBackground(t *testing.T) {
	srv, hits := serveFile(t, storetest.New(t))
	path := filepath.Join(t.TempDir(), "data", "ucrecords.sqlite")
	s := connect(t, Config{DBPath: path, SourcesPath: sources, FetchURL: srv.URL, UserAgent: "ucr-test"})
	// Calls never wait for the download. Until it is done they fail and say it is downloading.
	waitFor(t, "the search to work", func() bool {
		res := call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword"}, nil)
		return !res.IsError
	})
	if hits.Load() != 1 {
		t.Errorf("downloads = %d, want 1", hits.Load())
	}
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword"}, nil)
	if hits.Load() != 1 {
		t.Errorf("downloads after another call = %d, want 1", hits.Load())
	}
}

func TestCallWhileDownloadingSaysSo(t *testing.T) {
	srv, _ := serveFile(t, storetest.New(t))
	path := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	s := connect(t, Config{DBPath: path, SourcesPath: sources, FetchURL: srv.URL})
	// Whether the call lands before or after the download, it must not block, and an error must
	// say why the database is not there yet.
	res := call(t, s, "report_meetings", map[string]any{}, nil)
	if res.IsError {
		if msg := errorText(res); !strings.Contains(msg, "downloading") && !strings.Contains(msg, "database") {
			t.Errorf("error %q does not say the database is not ready", msg)
		}
	}
	waitFor(t, "the download", func() bool { return status(t, s, false).Status != "downloading" })
}

func TestOlderSchemaIsReplacedInTheBackground(t *testing.T) {
	srv, hits := serveFile(t, storetest.New(t))
	path := filepath.Join(t.TempDir(), "old.sqlite")
	createOld(t, path)
	s := connect(t, Config{DBPath: path, SourcesPath: sources, FetchURL: srv.URL})
	waitFor(t, "the report to work", func() bool {
		var res ReportResult
		return !call(t, s, "report_meetings", map[string]any{}, &res).IsError
	})
	if hits.Load() != 1 {
		t.Errorf("downloads = %d, want 1", hits.Load())
	}
}

func TestNoFetchKeepsTheErrorAndTheHint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.sqlite")
	s := connect(t, Config{DBPath: path, SourcesPath: sources})
	res := call(t, s, "report_meetings", map[string]any{}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "ucr update") {
		t.Errorf("error %q; want the ucr update hint", errorText(res))
	}
}

func TestUpdateDatabaseRespectsTheCooldown(t *testing.T) {
	src := storetest.New(t)
	srv, hits := serveFile(t, src)
	body, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	// A copy downloaded just now: inside the cooldown, so no download unless forced.
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	s := connect(t, Config{DBPath: path, SourcesPath: sources, FetchURL: srv.URL})
	if got := status(t, s, false); got.Status != "current" || hits.Load() != 0 {
		t.Fatalf("within the cooldown: %+v, downloads %d", got, hits.Load())
	}
	if got := status(t, s, true); got.Status != "downloading" && got.Status != "updated" {
		t.Fatalf("forced: %+v", got)
	}
	waitFor(t, "the forced download", func() bool { return status(t, s, false).Status == "updated" })
	if hits.Load() != 1 {
		t.Errorf("downloads = %d, want 1", hits.Load())
	}
}

func TestUpdateDatabaseReportsAMismatchedChecksum(t *testing.T) {
	srv, _ := serveFile(t, storetest.New(t))
	path := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	if err := os.WriteFile(path+".sha256", []byte(strings.Repeat("0", 64)+"  x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := connect(t, Config{DBPath: path, SourcesPath: sources, FetchURL: srv.URL})
	waitFor(t, "the failure", func() bool { return status(t, s, false).Status == "failed" })
	if got := status(t, s, false); !strings.Contains(got.Message, "checksum mismatch") {
		t.Errorf("message %q; want a checksum mismatch", got.Message)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a mismatched download replaced the database")
	}
}

func TestUpdateDatabaseIsOffWithNoFetch(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	if got := status(t, s, true); got.Status != "off" {
		t.Errorf("status %q; want off", got.Status)
	}
}

func TestSearchKeywordCitesItsSource(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword"}, &res)
	if res.ModeUsed != "keyword" || res.Notice != nil {
		t.Errorf("mode %q notice %v", res.ModeUsed, res.Notice)
	}
	if len(res.Passages) != 2 {
		t.Fatalf("got %d passages, want 2", len(res.Passages))
	}
	for _, p := range res.Passages {
		if p.Citation == "" || p.SourceURL == "" || p.SHA256 == "" || p.MatchedBy != "keyword" {
			t.Errorf("passage lacks provenance: %+v", p)
		}
	}
}

func TestDefaultModeIsHybridWhenTheModelIsInstalled(t *testing.T) {
	srv := fakeOllama(t, storetest.Model)
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, OllamaURL: srv.URL, Model: storetest.Model})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "hybrid" || res.Notice != nil {
		t.Errorf("mode %q notice %v; want hybrid, no notice", res.ModeUsed, res.Notice)
	}
	if len(res.Passages) == 0 || res.Passages[0].MatchedBy != "keyword+vector" {
		t.Errorf("not hybrid: %+v", res.Passages)
	}
}

func TestDefaultModeRevertsToKeywordWithANotice(t *testing.T) {
	srv := fakeOllama(t, "some-other-model:latest")
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, OllamaURL: srv.URL, Model: storetest.Model})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || res.Notice == nil || !strings.Contains(*res.Notice, "reverting to keyword search") {
		t.Fatalf("mode %q notice %v; want keyword with the revert notice", res.ModeUsed, res.Notice)
	}
	if len(res.Passages) == 0 || res.Passages[0].MatchedBy != "keyword" {
		t.Errorf("not keyword: %+v", res.Passages)
	}
}

func TestDefaultModeRevertsWhenNoServerAnswers(t *testing.T) {
	srv := fakeOllama(t)
	url := srv.URL
	srv.Close()
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, OllamaURL: url, Model: storetest.Model})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.Notice == nil || !strings.Contains(*res.Notice, "no Ollama server") {
		t.Errorf("notice = %v", res.Notice)
	}
}

func TestExplicitHybridWithNoModelIsAnError(t *testing.T) {
	srv := fakeOllama(t)
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, OllamaURL: srv.URL, Model: storetest.Model})
	res := call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "hybrid"}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "no embedding model found") {
		t.Errorf("explicit hybrid did not fail: %q", errorText(res))
	}
}

func TestSearchFilters(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword", "government": "example-city"}, &res)
	if len(res.Passages) != 1 || res.Passages[0].GovernmentID != "example-city" {
		t.Errorf("government: %+v", res.Passages)
	}
	res = SearchResult{}
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword", "kinds": []string{"minutes"}}, &res)
	if len(res.Passages) != 1 || res.Passages[0].Kind != "minutes" {
		t.Errorf("kinds: %+v", res.Passages)
	}
	res = SearchResult{}
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword", "since": "2026-04-01"}, &res)
	if len(res.Passages) != 1 || res.Passages[0].GovernmentID != "example-city" {
		t.Errorf("since: %+v", res.Passages)
	}
}

func TestSearchRejectsBadFilters(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	for _, args := range []map[string]any{
		{"question": "x", "kinds": []string{"budget"}},
		{"question": "x", "since": "01/03/2026"},
		{"question": "x", "mode": "fuzzy"},
	} {
		if res := call(t, s, "search_passages", args, nil); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestReportMeetingsRowsAndSummary(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var rows ReportResult
	call(t, s, "report_meetings", map[string]any{}, &rows)
	if len(rows.Rows) != 3 {
		t.Fatalf("rows = %d, want the 3 agendas and minutes", len(rows.Rows))
	}
	var lead *int64
	for _, r := range rows.Rows {
		if r.Kind == "minutes" {
			lead = r.PostedMinusMeetingDays
		}
	}
	if lead == nil || *lead != 3 {
		t.Errorf("minutes lead time = %v, want 3", lead)
	}
	var sum ReportResult
	call(t, s, "report_meetings", map[string]any{"summary": true, "government": "example-town"}, &sum)
	if len(sum.Summary) != 1 || sum.Summary[0].GovernmentID != "example-town" || sum.Summary[0].Documents != 2 {
		t.Errorf("summary = %+v", sum.Summary)
	}
}

func TestListGovernmentsWorkingOnly(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var all, working GovernmentList
	call(t, s, "list_governments", nil, &all)
	call(t, s, "list_governments", map[string]any{"working_only": true}, &working)
	if len(all.Governments) != 3 || len(working.Governments) != 2 {
		t.Errorf("all %d, working %d; want 3 and 2", len(all.Governments), len(working.Governments))
	}
}

func TestMinutesStatusDaysToPost(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, Admin: true})
	var res MinutesList
	call(t, s, "minutes_status", nil, &res)
	if len(res.Minutes) != 1 || res.Minutes[0].DaysToPost == nil || *res.Minutes[0].DaysToPost != 3 {
		t.Errorf("minutes_status = %+v", res.Minutes)
	}
}

func TestGetDocumentReturnsTheRecordOrAnEmptyObject(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, Admin: true})
	var rec map[string]any
	call(t, s, "get_document", map[string]any{"sha256": "aa11" + strings.Repeat("0", 60)}, &rec)
	if rec["government_id"] != "example-town" {
		t.Errorf("record = %v", rec)
	}
	var none map[string]any
	res := call(t, s, "get_document", map[string]any{"sha256": "nope"}, &none)
	if res.IsError || len(none) != 0 {
		t.Errorf("missing document: %v, error %v", none, res.IsError)
	}
}

func TestMissingDatabaseSaysHowToGetOne(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "absent.sqlite")
	s := connect(t, Config{DBPath: path, SourcesPath: sources})
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"search_passages", map[string]any{"question": "x", "mode": "keyword"}},
		{"report_meetings", map[string]any{}},
	} {
		res := call(t, s, tc.tool, tc.args, nil)
		msg := errorText(res)
		if !res.IsError || !strings.Contains(msg, "no database") || !strings.Contains(msg, "ucr update") {
			t.Errorf("%s: error %q; want no database and the ucr update hint", tc.tool, msg)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a read created the database file")
	}
}

func TestOlderSchemaSaysToReplaceIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.sqlite")
	s := connect(t, Config{DBPath: path, SourcesPath: sources})
	// Create an old-schema file with a documents table only.
	createOld(t, path)
	res := call(t, s, "report_meetings", map[string]any{}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "older schema") {
		t.Errorf("old schema: %q", errorText(res))
	}
}

func TestGovernmentArgumentIgnoresCaseAndAccents(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword", "government": "EXAMPLE-CITY"}, &res)
	if len(res.Passages) != 1 || res.Passages[0].GovernmentID != "example-city" {
		t.Errorf("government EXAMPLE-CITY: %+v", res.Passages)
	}
	var rows ReportResult
	call(t, s, "report_meetings", map[string]any{"government": "City of Sample"}, &rows)
	if len(rows.Rows) != 1 || rows.Rows[0].GovernmentID != "example-city" {
		t.Errorf("report government name: %+v", rows.Rows)
	}
}

func TestGovernmentArgumentTakesAList(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "keyword", "government": "example-town, EXAMPLE-CITY"}, &res)
	if len(res.Passages) != 2 {
		t.Errorf("two governments: %+v", res.Passages)
	}
}

func smallRunDB(t *testing.T) string {
	t.Helper()
	path := storetest.New(t)
	storetest.AddSmallSet(t, path)
	return path
}

func TestDefaultModelMissingUsesTheSmallRun(t *testing.T) {
	srv := fakeOllama(t, storetest.SmallModel)
	s := connect(t, Config{
		DBPath: smallRunDB(t), SourcesPath: sources,
		OllamaURL: srv.URL, Model: storetest.Model, SmallModel: storetest.SmallModel,
	})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.Notice == nil || !strings.Contains(*res.Notice, "using the small run "+storetest.SmallModel) {
		t.Fatalf("notice = %v; want the small-run notice", res.Notice)
	}
	if res.ModeUsed != "hybrid" {
		t.Errorf("mode = %q, want hybrid on the small run", res.ModeUsed)
	}
}

func TestNamedModelDoesNotFallBackToTheSmallRun(t *testing.T) {
	srv := fakeOllama(t, storetest.SmallModel)
	s := connect(t, Config{
		DBPath: smallRunDB(t), SourcesPath: sources,
		OllamaURL: srv.URL, Model: storetest.Model, SmallModel: storetest.SmallModel, ModelGiven: true,
	})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || res.Notice == nil || !strings.Contains(*res.Notice, "reverting to keyword search") {
		t.Errorf("mode %q notice %v; want keyword with the revert notice", res.ModeUsed, res.Notice)
	}
}

func TestNoSmallRunInTheDatabaseRevertsToKeyword(t *testing.T) {
	srv := fakeOllama(t, storetest.SmallModel)
	s := connect(t, Config{
		DBPath: storetest.New(t), SourcesPath: sources,
		OllamaURL: srv.URL, Model: storetest.Model, SmallModel: storetest.SmallModel,
	})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || res.Notice == nil || !strings.Contains(*res.Notice, "reverting to keyword search") {
		t.Errorf("mode %q notice %v; want keyword with the revert notice", res.ModeUsed, res.Notice)
	}
}

// Every tool must have an object as its input and output schema: the MCP clients reject a tools/list
// that has an array output, and a client then shows the whole server as failed to start.
func TestEveryToolHasObjectSchemas(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: sources, Admin: true})
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(list.Tools)
	if err != nil {
		t.Fatal(err)
	}
	var tools []struct {
		Name         string         `json:"name"`
		InputSchema  map[string]any `json:"inputSchema"`
		OutputSchema map[string]any `json:"outputSchema"`
	}
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) == 0 {
		t.Fatal("no tools")
	}
	for _, tool := range tools {
		if tool.InputSchema["type"] != "object" {
			t.Errorf("%s: inputSchema.type = %v, want object", tool.Name, tool.InputSchema["type"])
		}
		if tool.OutputSchema["type"] != "object" {
			t.Errorf("%s: outputSchema.type = %v, want object", tool.Name, tool.OutputSchema["type"])
		}
	}
}
