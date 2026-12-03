package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// connect runs a server with cfg and returns a client session to it.
func connect(t *testing.T, cfg Config) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	server := New(cfg)
	go func() { _ = server.Run(ctx, serverT) }()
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
	return names
}

func TestDefaultModeOffersOnlyTheReadOnlyTools(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml"})
	got := toolNames(t, s)
	sort.Strings(got)
	if strings.Join(got, ",") != "list_governments,search_passages" {
		t.Errorf("tools = %v, want the two read-only tools", got)
	}
}

func TestAdminModeAddsTheAdminReads(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml", Admin: true})
	names := toolNames(t, s)
	for _, want := range []string{"minutes_status", "get_document"} {
		if !strings.Contains(strings.Join(names, ","), want) {
			t.Errorf("%s missing from %v", want, names)
		}
	}
}

func TestSearchPassagesKeywordCitesItsSource(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml"})
	var hits []Passage
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &hits)
	if len(hits) != 2 {
		t.Fatalf("got %d passages, want 2: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if h.Citation == "" || h.SourceURL == "" || h.SHA256 == "" || h.MatchedBy != "keyword" {
			t.Errorf("passage lacks provenance: %+v", h)
		}
	}
}

func TestSearchPassagesFiltersByGovernment(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml"})
	var hits []Passage
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "government": "example-city"}, &hits)
	if len(hits) != 1 || hits[0].GovernmentID != "example-city" {
		t.Errorf("government filter = %+v", hits)
	}
}

func TestSearchPassagesRejectsAnUnknownMode(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml"})
	res := call(t, s, "search_passages", map[string]any{"question": "x", "mode": "fuzzy"}, nil)
	if !res.IsError {
		t.Error("an unknown mode was not an error")
	}
}

func TestHybridUsesTheEmbeddingModel(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{1, 0, 0}}})
	}))
	defer ollama.Close()
	s := connect(t, Config{
		DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml",
		OllamaURL: ollama.URL, Model: storetest.Model,
	})
	var hits []Passage
	call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "hybrid"}, &hits)
	if len(hits) == 0 || hits[0].MatchedBy != "keyword+vector" {
		t.Errorf("hybrid hits = %+v", hits)
	}
}

func TestListGovernments(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml"})
	var govs []Government
	call(t, s, "list_governments", nil, &govs)
	if len(govs) != 3 || govs[0].ID != "example-town" {
		t.Errorf("governments = %+v", govs)
	}
}

func TestMinutesStatusDaysToPost(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml", Admin: true})
	var rows []MinutesStatus
	call(t, s, "minutes_status", nil, &rows)
	if len(rows) != 1 || rows[0].GovernmentID != "example-town" {
		t.Fatalf("minutes_status = %+v", rows)
	}
	// Minutes for 2026-03-02, posted 2026-03-05: three days.
	if rows[0].DaysToPost == nil || *rows[0].DaysToPost != 3 {
		t.Errorf("days_to_post = %v, want 3", rows[0].DaysToPost)
	}
}

func TestGetDocumentReturnsTheRecordOrNull(t *testing.T) {
	s := connect(t, Config{DBPath: storetest.New(t), SourcesPath: "../governments/testdata/sources.yaml", Admin: true})
	var rec map[string]any
	call(t, s, "get_document", map[string]any{"sha256": "aa11" + strings.Repeat("0", 60)}, &rec)
	if rec["government_id"] != "example-town" {
		t.Errorf("record = %v", rec)
	}
	// A missing document is an empty object: the output schema of get_document is an object.
	var none map[string]any
	res := call(t, s, "get_document", map[string]any{"sha256": "nope"}, &none)
	if res.IsError || len(none) != 0 {
		t.Errorf("missing document: %v, error %v", none, res.IsError)
	}
}

func TestMissingDatabaseIsAToolError(t *testing.T) {
	s := connect(t, Config{DBPath: "/nonexistent/ucrecords.sqlite", SourcesPath: "../governments/testdata/sources.yaml"})
	res := call(t, s, "search_passages", map[string]any{"question": "x"}, nil)
	if !res.IsError {
		t.Error("a missing database was not reported as a tool error")
	}
}
