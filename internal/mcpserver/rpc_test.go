package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// rpcExchange sends each request line to ServeJSON and returns the decoded reply lines.
func rpcExchange(t *testing.T, cfg Config, requests ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	if err := ServeJSON(context.Background(), cfg, in, &out); err != nil {
		t.Fatalf("ServeJSON: %v", err)
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var reply map[string]any
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("reply is not JSON: %q: %v", line, err)
		}
		replies = append(replies, reply)
	}
	return replies
}

// errorOf returns the JSON-RPC error of a reply, or nil.
func errorOf(reply map[string]any) map[string]any {
	e, _ := reply["error"].(map[string]any)
	return e
}

func TestRPCPing(t *testing.T) {
	replies := rpcExchange(t, Config{DBPath: storetest.New(t), Version: "9.9.9"},
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if len(replies) != 1 || replies[0]["id"] != float64(1) || errorOf(replies[0]) != nil {
		t.Fatalf("replies = %v", replies)
	}
	if got := replies[0]["result"].(map[string]any)["version"]; got != "9.9.9" {
		t.Errorf("version = %v", got)
	}
}

func TestRPCSearchFallsBackToKeywordWithoutOllama(t *testing.T) {
	srv := fakeOllama(t)
	url := srv.URL
	srv.Close() // no Ollama server answers
	cfg := Config{DBPath: storetest.New(t), Embed: embed.Config{OllamaURL: url}, Model: storetest.Model}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":"q1","method":"search_passages","params":{"question":"bike lane"}}`)
	if errorOf(replies[0]) != nil {
		t.Fatalf("error: %v", errorOf(replies[0]))
	}
	if replies[0]["id"] != "q1" {
		t.Errorf("id not echoed: %v", replies[0]["id"])
	}
	res := replies[0]["result"].(map[string]any)
	if res["mode_used"] != "keyword" {
		t.Errorf("mode_used = %v, want keyword", res["mode_used"])
	}
	if notice, _ := res["notice"].(string); !strings.Contains(notice, "no Ollama server") {
		t.Errorf("notice = %v", res["notice"])
	}
	if passages := res["passages"].([]any); len(passages) != 2 {
		t.Errorf("got %d passages, want 2", len(passages))
	}
}

func TestRPCExplicitHybridFallsBackWithoutOllama(t *testing.T) {
	srv := fakeOllama(t)
	url := srv.URL
	srv.Close()
	cfg := Config{DBPath: storetest.New(t), Embed: embed.Config{OllamaURL: url}, Model: storetest.Model}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane","mode":"hybrid"}}`)
	if errorOf(replies[0]) != nil {
		t.Fatalf("explicit hybrid over RPC failed: %v", errorOf(replies[0]))
	}
	res := replies[0]["result"].(map[string]any)
	if res["mode_used"] != "keyword" {
		t.Errorf("mode_used = %v, want keyword", res["mode_used"])
	}
	if notice, _ := res["notice"].(string); !strings.Contains(notice, "reverting to keyword search") {
		t.Errorf("notice = %v", res["notice"])
	}
}

func TestRPCExplicitVectorStillFailsWithoutModel(t *testing.T) {
	srv := fakeOllama(t)
	url := srv.URL
	srv.Close()
	cfg := Config{DBPath: storetest.New(t), Embed: embed.Config{OllamaURL: url}, Model: storetest.Model}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":2,"method":"search_passages","params":{"question":"bike lane","mode":"vector"}}`)
	if e := errorOf(replies[0]); e == nil || !strings.Contains(e["message"].(string), "no embedding model found") {
		t.Errorf("vector without a model: error = %v", e)
	}
}

func TestRPCSearchUsesOllamaWhenItIsThere(t *testing.T) {
	srv := fakeOllama(t, storetest.Model)
	cfg := Config{DBPath: storetest.New(t), Embed: embed.Config{OllamaURL: srv.URL}, Model: storetest.Model}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":2,"method":"search_passages","params":{"question":"bike lane"}}`)
	res := replies[0]["result"].(map[string]any)
	if res["mode_used"] != "hybrid" || res["notice"] != nil {
		t.Errorf("mode_used = %v notice = %v, want hybrid with no notice", res["mode_used"], res["notice"])
	}
}

func TestRPCReportAndGovernments(t *testing.T) {
	cfg := Config{DBPath: storetest.New(t)}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":3,"method":"report_meetings","params":{"summary":true}}`,
		`{"jsonrpc":"2.0","id":4,"method":"list_governments","params":{"working_only":true}}`)
	if errorOf(replies[0]) != nil || errorOf(replies[1]) != nil {
		t.Fatalf("errors: %v %v", errorOf(replies[0]), errorOf(replies[1]))
	}
	if _, ok := replies[0]["result"].(map[string]any)["summary"]; !ok {
		t.Errorf("report result has no summary: %v", replies[0]["result"])
	}
	if gov := replies[1]["result"].(map[string]any)["governments"]; gov == nil {
		t.Errorf("no governments: %v", replies[1]["result"])
	}
}

func TestRPCErrorCodes(t *testing.T) {
	cfg := Config{DBPath: storetest.New(t)}
	cases := []struct {
		name    string
		request string
		code    float64
	}{
		{"parse error", `{"jsonrpc":"2.0",`, -32700},
		{"wrong version", `{"jsonrpc":"1.0","id":1,"method":"ping"}`, -32600},
		{"no method", `{"jsonrpc":"2.0","id":1}`, -32600},
		{"unknown method", `{"jsonrpc":"2.0","id":1,"method":"update_database"}`, -32601},
		{"params not an object", `{"jsonrpc":"2.0","id":1,"method":"search_passages","params":[1]}`, -32602},
		{"tool refuses the mode", `{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"x","mode":"bogus"}}`, -32000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replies := rpcExchange(t, cfg, tc.request)
			if len(replies) != 1 {
				t.Fatalf("got %d replies", len(replies))
			}
			e := errorOf(replies[0])
			if e == nil {
				t.Fatalf("no error: %v", replies[0])
			}
			if e["code"] != tc.code {
				t.Errorf("code = %v, want %v (%v)", e["code"], tc.code, e["message"])
			}
			if _, ok := replies[0]["result"]; ok {
				t.Errorf("error reply carries a result: %v", replies[0])
			}
		})
	}
}

func TestRPCNotificationGetsNoReply(t *testing.T) {
	cfg := Config{DBPath: storetest.New(t)}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","method":"ping"}`,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`)
	if len(replies) != 1 || replies[0]["id"] != float64(5) {
		t.Errorf("replies = %v, want only the reply to id 5", replies)
	}
}

func TestRPCAnswersInOrderOnOneStream(t *testing.T) {
	cfg := Config{DBPath: storetest.New(t)}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		"",
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if len(replies) != 2 || replies[0]["id"] != float64(1) || replies[1]["id"] != float64(2) {
		t.Errorf("replies = %v", replies)
	}
}

func TestRPCNeverDownloads(t *testing.T) {
	// A database that is missing, and a published copy that would fix it. The loop must not fetch.
	srv, hits := serveFile(t, storetest.New(t))
	cfg := Config{
		DBPath:   filepath.Join(t.TempDir(), "missing.sqlite"),
		FetchURL: srv.URL,
	}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane","mode":"keyword"}}`)
	if hits.Load() != 0 {
		t.Errorf("the server fetched the database %d times", hits.Load())
	}
	e := errorOf(replies[0])
	if e == nil || !strings.Contains(e["message"].(string), "ucr update") {
		t.Errorf("error = %v; want the hint to run ucr update", e)
	}
}

// The report's JSON-RPC rows: a field missing in the database is null, never "".
func TestRPCReportRowsWriteNullForMissingValues(t *testing.T) {
	replies := rpcExchange(t, Config{DBPath: storetest.New(t)},
		`{"jsonrpc":"2.0","id":1,"method":"report_meetings","params":{}}`)
	if e := errorOf(replies[0]); e != nil {
		t.Fatalf("error: %v", e)
	}
	rows, _ := replies[0]["result"].(map[string]any)["rows"].([]any)
	byURL := map[string]map[string]any{}
	for _, r := range rows {
		row := r.(map[string]any)
		byURL[row["source_url"].(string)] = row
	}
	isNull := func(url, field string) {
		t.Helper()
		value, present := byURL[url][field]
		if !present || value != nil {
			t.Errorf("%s %s = %#v (present %v), want null", url, field, value, present)
		}
	}
	isNull("https://example.org/agenda-0401.pdf", "posted_at")
	isNull("https://example.org/agenda-0401.pdf", "posted_minus_meeting_days")
	isNull("https://example.org/agenda-0202.pdf", "meeting_id")
	isNull("https://example.org/agenda-0202.pdf", "meeting_type")
	if got := byURL["https://example.org/agenda-0401.pdf"]["meeting_type"]; got != "Official" {
		t.Errorf("April agenda meeting_type = %#v, want Official", got)
	}
	if got := byURL["https://example.org/agenda-0202.pdf"]["posted_at"]; got != "2026-01-30T12:00:00" {
		t.Errorf("February agenda posted_at = %#v", got)
	}
}
