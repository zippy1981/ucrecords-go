package governments

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndWorking(t *testing.T) {
	all, err := Load(filepath.Join("testdata", "sources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("got %d governments, want 3", len(all))
	}
	working := Working(all)
	if len(working) != 2 {
		t.Errorf("working = %d, want 2", len(working))
	}
	if !all[0].Verify {
		t.Error("verify flag not read")
	}
}

func TestLoadRejectsDuplicateIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.yaml")
	writeFile(t, path, "governments:\n  - id: a\n  - id: a\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("error = %v, want duplicate id", err)
	}
}

func TestLoadRejectsMissingID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "noid.yaml")
	writeFile(t, path, "governments:\n  - name: no id here\n")
	if _, err := Load(path); err == nil {
		t.Fatal("entry without an id was accepted")
	}
}

func TestTableFooter(t *testing.T) {
	all, _ := Load(filepath.Join("testdata", "sources.yaml"))
	out := Table(all)
	if !strings.HasSuffix(out, "3 governments, 2 working") {
		t.Errorf("footer wrong:\n%s", out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
