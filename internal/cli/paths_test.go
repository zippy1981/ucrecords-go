package cli

import (
	"path/filepath"
	"testing"
)

// The default database lives under the home directory. os.UserHomeDir reads $HOME on Unix
// and %USERPROFILE% on Windows, so both are set here.
func TestDefaultDBPathIsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	want := filepath.Join(home, ".ucrecords", "data", "ucrecords.sqlite")
	if got := defaultDBPath(); got != want {
		t.Errorf("defaultDBPath() = %q, want %q", got, want)
	}
}
