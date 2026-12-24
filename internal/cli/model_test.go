package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
)

func TestModelDownloadsOnceAndTheHelperThenWorks(t *testing.T) {
	db := withHelper(t, embedtest.OK)
	target := filepath.Join(t.TempDir(), "models", "m.gguf")
	t.Setenv(embedModelEnv, target)

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Write([]byte("model"))
	}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256([]byte("model"))
	real := embedModelSource
	embedModelSource = embed.ModelSource{URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), Size: 5}
	t.Cleanup(func() { embedModelSource = real })

	for i, want := range []string{"saved " + target, "already there"} {
		code, out, errw := run(t, "model")
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("run %d: exit %d, %q %q; want %q", i+1, code, out, errw, want)
		}
	}
	if hits != 1 {
		t.Errorf("downloads = %d, want 1", hits)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := run(t, "ask", "bike lane", "--db", db, "-m", "vector"); code != 0 {
		t.Errorf("vector search after the download: exit %d: %s", code, errw)
	}
}
