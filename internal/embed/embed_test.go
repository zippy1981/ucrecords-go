package embed_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
)

func TestMain(m *testing.M) {
	embedtest.Main()
	os.Exit(m.Run())
}

// ollamaServer answers every embed request with the vector (0, 1).
func ollamaServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": embed.HelperModel}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float64{{0, 1}}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestHelperAnswersWithoutOllama(t *testing.T) {
	c := embedtest.Helper(t, embedtest.OK)
	if reason := c.ModelReason(context.Background(), embed.HelperModel); reason != "" {
		t.Fatalf("not usable: %s", reason)
	}
	vec, err := c.Query(context.Background(), embed.HelperModel, "bike lane")
	if err != nil {
		t.Fatal(err)
	}
	if len(vec) != 768 || vec[0] != 1 {
		t.Errorf("vector of %d dimensions starting %v", len(vec), vec[:1])
	}
}

func TestQuestionGoesOverThePipeAndNotTheCommandLine(t *testing.T) {
	c := embedtest.Helper(t, embedtest.EchoArgs)
	question := "José \"quoted\"\nsecond line"
	_, err := c.Query(context.Background(), embed.HelperModel, question)
	if err == nil {
		t.Fatal("the stand-in replies with an error")
	}
	args, text, _ := strings.Cut(err.Error(), " text=")
	if strings.Contains(args, "José") {
		t.Errorf("the question is on the command line: %s", args)
	}
	if want := `"search_query: José \"quoted\"\nsecond line"`; text != want {
		t.Errorf("text sent = %s, want %s", text, want)
	}
}

func TestHelperFailuresAreErrors(t *testing.T) {
	for behaviour, want := range map[string]string{
		embedtest.ErrorLine: "the text is empty",
		embedtest.Crash:     "cannot map the model",
		embedtest.Garbage:   "unreadable reply",
		embedtest.Short:     "3 dimensions, want 768",
		embedtest.Zero:      "not usable",
		embedtest.Flood:     "ucr-embed:",
	} {
		t.Run(behaviour, func(t *testing.T) {
			c := embedtest.Helper(t, behaviour)
			vec, err := c.Query(context.Background(), embed.HelperModel, "bike lane")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("vector %d long, error %v; want an error with %q", len(vec), err, want)
			}
		})
	}
}

func TestHungHelperIsStopped(t *testing.T) {
	c := embedtest.Helper(t, embedtest.Hang)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Query(ctx, embed.HelperModel, "bike lane")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want a deadline", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestNamedOllamaServerIsUsedInsteadOfTheHelper(t *testing.T) {
	c := embedtest.Helper(t, embedtest.OK)
	c.OllamaURL, c.OllamaGiven = ollamaServer(t), true
	vec, err := c.Query(context.Background(), embed.HelperModel, "bike lane")
	if err != nil || len(vec) != 2 {
		t.Errorf("vector %v, error %v; want the server's", vec, err)
	}
}

func TestOllamaIsUsedWhenTheHelperCannotBe(t *testing.T) {
	for name, change := range map[string]func(*embed.Config){
		"no helper":  func(c *embed.Config) { c.Helper = "" },
		"no program": func(c *embed.Config) { c.Helper = filepath.Join(t.TempDir(), "absent") },
		"no model":   func(c *embed.Config) { c.ModelFile = filepath.Join(t.TempDir(), "absent") },
	} {
		t.Run(name, func(t *testing.T) {
			c := embedtest.Helper(t, embedtest.OK)
			c.OllamaURL = ollamaServer(t)
			change(&c)
			vec, err := c.Query(context.Background(), embed.HelperModel, "bike lane")
			if err != nil || len(vec) != 2 {
				t.Errorf("vector %v, error %v; want the server's", vec, err)
			}
		})
	}
}

func TestHelperIsNotUsedForAnotherModel(t *testing.T) {
	c := embedtest.Helper(t, embedtest.OK)
	if c.HelperReady("all-minilm") {
		t.Error("the helper has only the nomic model")
	}
	if reason := c.ModelReason(context.Background(), "all-minilm"); !strings.HasPrefix(reason, "no Ollama server") {
		t.Errorf("reason = %q", reason)
	}
}

func TestMissingModelFileIsNamed(t *testing.T) {
	c := embedtest.Helper(t, embedtest.OK)
	c.ModelFile = filepath.Join(t.TempDir(), "absent.gguf")
	reason := c.ModelReason(context.Background(), embed.HelperModel)
	if !strings.Contains(reason, c.ModelFile) || !strings.Contains(reason, "`ucr model`") || !strings.Contains(reason, "no Ollama server") {
		t.Errorf("reason = %q", reason)
	}
}
