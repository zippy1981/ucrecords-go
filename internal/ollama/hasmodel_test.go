package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func tagsServer(t *testing.T, names ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		var models []map[string]string
		for _, n := range names {
			models = append(models, map[string]string{"name": n, "model": n})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHasModel(t *testing.T) {
	cases := []struct {
		name   string
		model  string
		have   []string
		expect bool
	}{
		{"exact tag", "nomic-embed-text:v1.5", []string{"nomic-embed-text:v1.5"}, true},
		{"other tag only", "nomic-embed-text:v1.5", []string{"nomic-embed-text:latest"}, false},
		{"untagged matches latest", "nomic-embed-text", []string{"nomic-embed-text:latest"}, true},
		{"absent", "nomic-embed-text:v1.5", []string{"qwen3:8b"}, false},
		{"empty list", "nomic-embed-text:v1.5", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := tagsServer(t, c.have...)
			got, err := New(srv.URL, c.model).HasModel(context.Background())
			if err != nil || got != c.expect {
				t.Errorf("HasModel = %v, %v; want %v", got, err, c.expect)
			}
		})
	}
}

func TestHasModelUnreachableIsAnError(t *testing.T) {
	srv := tagsServer(t)
	url := srv.URL
	srv.Close()
	if _, err := New(url, "m").HasModel(context.Background()); err == nil {
		t.Fatal("unreachable server reported no error")
	}
}
