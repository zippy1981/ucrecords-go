package mcpserver

import (
	"os"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func TestMain(m *testing.M) {
	embedtest.Main() // plays the ucr-embed helper when a test starts this binary as one
	os.Exit(m.Run())
}

func nomicDB(t *testing.T) string {
	t.Helper()
	db := storetest.New(t)
	storetest.RenameModel(t, db, embed.HelperModel, 768)
	return db
}

func TestHelperServesHybridWithoutOllama(t *testing.T) {
	s := connect(t, Config{DBPath: nomicDB(t), Embed: embedtest.Helper(t, embedtest.OK), Model: embed.HelperModel})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "hybrid" || res.Notice != nil {
		t.Errorf("mode %q, notice %v", res.ModeUsed, res.Notice)
	}
	if len(res.Passages) == 0 || res.Passages[0].MatchedBy != "keyword+vector" {
		t.Errorf("passages = %+v", res.Passages)
	}
}

func TestFailedHelperGivesKeywordResultsWithANotice(t *testing.T) {
	s := connect(t, Config{DBPath: nomicDB(t), Embed: embedtest.Helper(t, embedtest.Crash), Model: embed.HelperModel})
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || res.Notice == nil || !strings.Contains(*res.Notice, "cannot map the model") {
		t.Errorf("mode %q, notice %v", res.ModeUsed, res.Notice)
	}
	if len(res.Passages) == 0 {
		t.Error("no keyword results")
	}
	failed := call(t, s, "search_passages", map[string]any{"question": "bike lane", "mode": "vector"}, nil)
	if !failed.IsError {
		t.Error("an explicit vector search must fail, not change mode")
	}
}

// The helper's output must never reach stdout, which carries the JSON-RPC and MCP protocols.
func TestHelperOutputStaysOutOfTheReplies(t *testing.T) {
	cfg := Config{DBPath: nomicDB(t), Embed: embedtest.Helper(t, embedtest.Garbage), Model: embed.HelperModel}
	replies := rpcExchange(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if len(replies) != 2 || replies[0]["error"] != nil || replies[1]["id"] != float64(2) {
		t.Errorf("replies = %v", replies)
	}
}
