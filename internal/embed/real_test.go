package embed_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
)

// These tests run the real ucr-embed. They are skipped unless the environment names one, so the
// ordinary tests need no C++ compiler, model or network. The helper job in ci.yml sets both.
const (
	realHelperEnv = "UCR_EMBED_TEST_HELPER"
	realModelEnv  = "UCR_EMBED_TEST_MODEL"
)

func realHelper(t *testing.T) embed.Config {
	t.Helper()
	helper, model := os.Getenv(realHelperEnv), os.Getenv(realModelEnv)
	if helper == "" || model == "" {
		t.Skipf("set %s and %s to test the real helper", realHelperEnv, realModelEnv)
	}
	c := embed.Config{Helper: helper, ModelFile: model}
	if !c.HelperReady(embed.HelperModel) {
		t.Fatalf("the helper %s or its model %s is not there", helper, model)
	}
	return c
}

// The stored chunk vectors came from Ollama. A helper whose vectors differ would rank passages
// wrongly without any error, so each platform's build is compared with vectors Ollama made.
func TestRealHelperMatchesOllama(t *testing.T) {
	c := realHelper(t)
	raw, err := os.ReadFile("testdata/ollama-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []struct {
		Question  string    `json:"question"`
		Embedding []float64 `json:"embedding"`
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("no reference vectors")
	}
	for _, w := range want {
		got, err := c.Query(context.Background(), embed.HelperModel, w.Question)
		if err != nil {
			t.Errorf("%q: %v", w.Question, err)
			continue
		}
		if cos := cosine(got, w.Embedding); cos < 0.999 {
			t.Errorf("%q: cosine %.6f with Ollama's vector, want at least 0.999", w.Question, cos)
		} else {
			t.Logf("%q: cosine %.6f", w.Question, cos)
		}
	}
}

func TestRealHelperReportsABadModelFile(t *testing.T) {
	c := realHelper(t)
	c.ModelFile = t.TempDir() + "/not-a-model.gguf"
	if err := os.WriteFile(c.ModelFile, []byte("not a model"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Query(context.Background(), embed.HelperModel, "bike lane"); err == nil || !strings.Contains(err.Error(), "cannot load the model") {
		t.Errorf("err = %v; want the helper's own message", err)
	}
}

func cosine(a, b []float64) float64 {
	if len(a) != len(b) {
		return 0
	}
	var dot, aa, bb float64
	for i := range a {
		dot += a[i] * b[i]
		aa += a[i] * a[i]
		bb += b[i] * b[i]
	}
	return dot / math.Sqrt(aa*bb)
}
