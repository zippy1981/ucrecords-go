package embed_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/embed"
)

const modelBody = "not really a model"

// modelServer serves body, and returns the source that expects modelBody.
func modelServer(t *testing.T, status int, body string) embed.ModelSource {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256([]byte(modelBody))
	return embed.ModelSource{URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(modelBody))}
}

func TestFetchModel(t *testing.T) {
	src := modelServer(t, http.StatusOK, modelBody)
	target := filepath.Join(t.TempDir(), "models", "m.gguf")
	fetched, err := embed.FetchModel(context.Background(), src, target, "ucr-test", io.Discard)
	if err != nil || !fetched {
		t.Fatalf("fetched %v, err %v", fetched, err)
	}
	if got, _ := os.ReadFile(target); string(got) != modelBody {
		t.Errorf("model file = %q", got)
	}
	src.URL = "http://127.0.0.1:1" // the second time needs no server
	if fetched, err := embed.FetchModel(context.Background(), src, target, "ucr-test", io.Discard); err != nil || fetched {
		t.Errorf("again: fetched %v, err %v; want nothing to do", fetched, err)
	}
}

func TestFetchModelLeavesNothingAfterAFailure(t *testing.T) {
	for name, src := range map[string]embed.ModelSource{
		"HTTP error":     modelServer(t, http.StatusNotFound, "no"),
		"too short":      modelServer(t, http.StatusOK, modelBody[:5]),
		"too long":       modelServer(t, http.StatusOK, modelBody+"!"),
		"wrong contents": modelServer(t, http.StatusOK, strings.ToUpper(modelBody)),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := embed.FetchModel(context.Background(), src, filepath.Join(dir, "m.gguf"), "ucr-test", io.Discard); err == nil {
				t.Error("want an error")
			}
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestFetchModelKeepsAFileItDoesNotKnow(t *testing.T) {
	src := modelServer(t, http.StatusOK, modelBody)
	target := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(target, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := embed.FetchModel(context.Background(), src, target, "ucr-test", io.Discard); err == nil || !strings.Contains(err.Error(), "remove it") {
		t.Errorf("err = %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "mine" {
		t.Errorf("the file was replaced: %q", got)
	}
}

func TestFetchModelRemovesOnlyStalePartials(t *testing.T) {
	src := modelServer(t, http.StatusOK, modelBody)
	dir := t.TempDir()
	stale, running := filepath.Join(dir, "ucr-model-1.part"), filepath.Join(dir, "ucr-model-2.part")
	for _, p := range []string{stale, running} {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := embed.FetchModel(context.Background(), src, filepath.Join(dir, "m.gguf"), "ucr-test", io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the stale partial is still there")
	}
	if _, err := os.Stat(running); err != nil {
		t.Error("a partial that may be in use was removed")
	}
}
