package mcpserver

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// missingModel is a server config with a helper whose model file is not there yet, and no Ollama.
func missingModel(t *testing.T, db string, body string) (cfg Config, hits func() int32) {
	t.Helper()
	file := t.TempDir() + "/model"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, count := serveFile(t, file)
	sum := sha256.Sum256([]byte("model"))
	c := embedtest.Helper(t, embedtest.OK)
	c.ModelFile = t.TempDir() + "/models/m.gguf"
	c.OllamaURL = "http://127.0.0.1:1"
	return Config{
		DBPath: db, Embed: c, Model: embed.HelperModel,
		ModelSource: embed.ModelSource{URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: 5},
	}, count.Load
}

func TestMissingModelIsFetchedAndThenUsed(t *testing.T) {
	cfg, hits := missingModel(t, nomicDB(t), "model")
	s := connect(t, cfg)
	var res SearchResult
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || res.Notice == nil || !strings.Contains(*res.Notice, "downloading in the background") || len(res.Passages) == 0 {
		t.Fatalf("first search: mode %q, notice %v, %d passages", res.ModeUsed, res.Notice, len(res.Passages))
	}
	waitFor(t, "hybrid search", func() bool {
		var res SearchResult
		call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
		return res.ModeUsed == "hybrid" && res.Notice == nil
	})
	if hits() != 1 {
		t.Errorf("downloads = %d, want 1", hits())
	}
}

func TestFailedModelDownloadIsReportedAndNotRepeated(t *testing.T) {
	cfg, hits := missingModel(t, nomicDB(t), "wrong")
	s := connect(t, cfg)
	var res SearchResult
	waitFor(t, "the failure", func() bool {
		res = SearchResult{}
		call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
		return res.Notice != nil && strings.Contains(*res.Notice, "damaged")
	})
	call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
	if res.ModeUsed != "keyword" || hits() != 1 {
		t.Errorf("mode %q, downloads %d; want keyword and 1", res.ModeUsed, hits())
	}
}

func TestModelIsNotFetchedWithoutNeed(t *testing.T) {
	noVectors := nomicDB(t)
	db, err := sql.Open("sqlite", noVectors)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM chunk_vector_blocks`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"models":[{"name":"` + embed.HelperModel + `"}]}`))
	}))
	t.Cleanup(ollama.Close)

	for name, change := range map[string]func(*Config){
		"the database has no vectors": func(c *Config) { c.DBPath = noVectors },
		"fetching is off":             func(c *Config) { c.ModelSource = embed.ModelSource{} },
		"there is no helper":          func(c *Config) { c.Embed.Helper = "" },
		"Ollama has the model":        func(c *Config) { c.Embed.OllamaURL = ollama.URL },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, hits := missingModel(t, storetest.New(t), "model")
			storetest.RenameModel(t, cfg.DBPath, embed.HelperModel, 768)
			change(&cfg)
			s := connect(t, cfg)
			var res SearchResult
			call(t, s, "search_passages", map[string]any{"question": "bike lane"}, &res)
			if res.Notice == nil || strings.Contains(*res.Notice, "downloading") || hits() != 0 {
				t.Errorf("notice %v, downloads %d", res.Notice, hits())
			}
		})
	}
}
