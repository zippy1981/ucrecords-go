package cli

import (
	"io"
	"os"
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

// UCR_DATA_DIR is the folder itself: the database is the file inside it, whatever HOME is.
func TestDataDirEnvOverridesHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	dir := filepath.Join(t.TempDir(), "outside-webroot")
	t.Setenv("UCR_DATA_DIR", dir)

	if got, want := defaultDBPath(), filepath.Join(dir, "ucrecords.sqlite"); got != want {
		t.Errorf("defaultDBPath() = %q, want %q", got, want)
	}
}

// An empty UCR_DATA_DIR is no override.
func TestEmptyDataDirEnvIsIgnored(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("UCR_DATA_DIR", "")

	want := filepath.Join(home, ".ucrecords", "data", "ucrecords.sqlite")
	if got := defaultDBPath(); got != want {
		t.Errorf("defaultDBPath() = %q, want %q", got, want)
	}
}

// ensureHomeFolder creates the override folder, not ~/.ucrecords, when UCR_DATA_DIR is set.
func TestEnsureHomeFolderCreatesTheDataDirEnv(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	dir := filepath.Join(t.TempDir(), "outside-webroot")
	t.Setenv("UCR_DATA_DIR", dir)

	ensureHomeFolder(io.Discard)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("UCR_DATA_DIR not created: %v", err)
	}
}
