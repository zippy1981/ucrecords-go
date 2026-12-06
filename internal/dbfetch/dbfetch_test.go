package dbfetch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStalePartialsOlderThanAnHourAreRemoved(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "ucrecords-download-1.part")
	fresh := filepath.Join(dir, "ucrecords-download-2.part")
	keep := filepath.Join(dir, "ucrecords.sqlite")
	for _, p := range []string{old, fresh, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	removeStalePartials(dir)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("an old partial download was kept")
	}
	for _, p := range []string{fresh, keep} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", filepath.Base(p), err)
		}
	}
}
