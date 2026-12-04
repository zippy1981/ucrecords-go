package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbedQueryAddsPrefixAndReturnsVector(t *testing.T) {
	var got embedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{0.5, 0.25, 0}}})
	}))
	defer srv.Close()

	vec, err := New(srv.URL+"/", "nomic-embed-text:v1.5").EmbedQuery(context.Background(), "bike lane")
	if err != nil {
		t.Fatal(err)
	}
	if len(vec) != 3 || vec[0] != 0.5 {
		t.Errorf("vector = %v", vec)
	}
	if got.Model != "nomic-embed-text:v1.5" || len(got.Input) != 1 || got.Input[0] != NomicQueryPrefix+"bike lane" {
		t.Errorf("request = %+v", got)
	}
}

func TestEmbedQueryReportsServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "model not found", http.StatusNotFound)
	}))
	defer srv.Close()
	_, err := New(srv.URL, "missing").EmbedQuery(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("error = %v, want the server's message", err)
	}
}

func TestEmbedQueryReportsUnreachableServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	_, err := New(url, "m").EmbedQuery(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "is it running") {
		t.Fatalf("error = %v, want a hint to start Ollama", err)
	}
}

// A model that is not nomic takes its query without a prefix; a nomic query carries one.
func TestQueryPrefixFollowsTheModel(t *testing.T) {
	if got := QueryPrefixFor("all-minilm"); got != "" {
		t.Errorf("all-minilm: want no prefix, got %q", got)
	}
	if got := QueryPrefixFor("nomic-embed-text:v1.5"); got != NomicQueryPrefix {
		t.Errorf("nomic: want %q, got %q", NomicQueryPrefix, got)
	}
	if New("http://x", "all-minilm").QueryPrefix != "" {
		t.Error("the client for all-minilm should carry no prefix")
	}
}
