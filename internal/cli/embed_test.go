package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// withHelper installs the stand-in helper through the environment, as a website would, and returns
// a database whose vectors are the helper's model's. No Ollama server is named.
func withHelper(t *testing.T, behaviour string) string {
	t.Helper()
	c := embedtest.Helper(t, behaviour)
	t.Setenv(embedHelperEnv, c.Helper)
	t.Setenv(embedModelEnv, c.ModelFile)
	t.Setenv("UCR_OLLAMA_URL", "")
	t.Setenv("UCR_MODEL", "")
	db := storetest.New(t)
	storetest.RenameModel(t, db, embed.HelperModel, 768)
	return db
}

func TestHybridWithTheHelperNeedsNoOllama(t *testing.T) {
	db := withHelper(t, embedtest.OK)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "-f", "json")
	if code != 0 || errw != "" {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(out, `"match": "keyword+vector"`) {
		t.Errorf("not hybrid:\n%s", out)
	}
}

func TestFailedHelperRevertsOnlyWhenNoModeWasAsked(t *testing.T) {
	db := withHelper(t, embedtest.Crash)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "-f", "json")
	if code != 0 || !strings.Contains(errw, "cannot map the model") || !strings.Contains(errw, "reverting to keyword search") {
		t.Errorf("exit %d, stderr %q; want keyword results and the reason", code, errw)
	}
	if !strings.Contains(out, `"match": "keyword"`) || strings.Contains(out, "vector") {
		t.Errorf("not keyword search:\n%s", out)
	}

	code, _, errw = run(t, "ask", "bike lane", "--db", db, "-m", "hybrid")
	if code != 1 || strings.Contains(errw, "reverting") {
		t.Errorf("explicit hybrid: exit %d, stderr %q; want a failure", code, errw)
	}
}

func TestHelperSettings(t *testing.T) {
	config := func(args ...string) embed.Config {
		flags := newFlagSet("test", nil)
		url := flags.String("ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL), "")
		if err := flags.Parse(args); err != nil {
			t.Fatal(err)
		}
		return embedConfig(flags, *url)
	}
	t.Setenv("UCR_OLLAMA_URL", "")
	t.Setenv(embedModelEnv, "")
	t.Setenv(embedHelperEnv, "/opt/ucr-embed")
	c := config()
	if c.Helper != "/opt/ucr-embed" || c.OllamaGiven {
		t.Errorf("config = %+v", c)
	}
	if want := filepath.Join(".ucrecords", "models", embedModelName); !strings.HasSuffix(c.ModelFile, want) {
		t.Errorf("model file = %s, want it to end in %s", c.ModelFile, want)
	}
	if c := config("--ollama-url", "http://127.0.0.1:1"); !c.OllamaGiven {
		t.Error("the flag names a server")
	}
	t.Setenv(embedHelperEnv, embedHelperOff)
	if c := config(); c.Helper != "" {
		t.Errorf("helper = %q after turning it off", c.Helper)
	}
	t.Setenv("UCR_OLLAMA_URL", "http://127.0.0.1:1")
	if c := config(); !c.OllamaGiven {
		t.Error("the environment names a server")
	}
}
