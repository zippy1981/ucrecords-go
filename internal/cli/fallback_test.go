package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// ollamaWith serves /api/tags listing installed, and /api/embed with a fixed vector.
func ollamaWith(t *testing.T, installed ...string) *httptest.Server {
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
			// Like Ollama: a model that is not installed is an error, not a vector.
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			for _, n := range installed {
				if n == req.Model {
					_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{1, 0, 0}}})
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"model '` + req.Model + `' not found"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUnspecifiedModeIsHybridWhenTheModelIsInstalled(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t, storetest.Model)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "--ollama-url", srv.URL,
		"--model", storetest.Model, "-f", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if strings.Contains(errw, "reverting") {
		t.Errorf("reverted although the model is installed: %s", errw)
	}
	if !strings.Contains(out, `"match": "keyword+vector"`) {
		t.Errorf("not hybrid:\n%s", out)
	}
}

func TestUnspecifiedModeRevertsToKeywordWhenTheModelIsMissing(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t, "some-other-model:latest")
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "--ollama-url", srv.URL,
		"--model", storetest.Model, "-f", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(errw, "no embedding model found") || !strings.Contains(errw, "reverting to keyword search") {
		t.Errorf("no notice about reverting: %q", errw)
	}
	if !strings.Contains(out, `"match": "keyword"`) || strings.Contains(out, "vector") {
		t.Errorf("not keyword search:\n%s", out)
	}
}

func TestUnspecifiedModeRevertsWhenNoServerIsRunning(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t)
	url := srv.URL
	srv.Close()
	code, out, errw := run(t, "search", "bike lane", "--db", db, "--ollama-url", url, "-f", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(errw, "no Ollama server at") || !strings.Contains(errw, "reverting to keyword search") {
		t.Errorf("notice = %q", errw)
	}
	if !strings.Contains(out, `"match": "keyword"`) {
		t.Errorf("not keyword search:\n%s", out)
	}
}

func TestExplicitHybridDoesNotRevert(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t)
	code, _, errw := run(t, "ask", "bike lane", "--db", db, "--ollama-url", srv.URL,
		"--model", storetest.Model, "-m", "hybrid")
	if code == 0 || strings.Contains(errw, "reverting") {
		t.Errorf("explicit -m hybrid: exit %d, stderr %q; want a failure, not a silent change", code, errw)
	}
}

func TestExplicitKeywordNeverChecksOllama(t *testing.T) {
	db := storetest.New(t)
	code, _, errw := run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "--ollama-url", "http://127.0.0.1:1")
	if code != 0 || errw != "" {
		t.Errorf("exit %d, stderr %q; keyword search must need no Ollama", code, errw)
	}
}
