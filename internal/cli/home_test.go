package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCreatesTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var out, errw bytes.Buffer
	if code := Run([]string{"version"}, &out, &errw); code != 0 {
		t.Fatalf("version exit %d: %s", code, errw.String())
	}
	if info, err := os.Stat(filepath.Join(home, ".ucrecords", "data")); err != nil || !info.IsDir() {
		t.Errorf("~/.ucrecords/data not created: %v", err)
	}
	if errw.Len() != 0 {
		t.Errorf("unexpected warning: %s", errw.String())
	}
}

func TestRunWarnsAndContinuesWhenTheHomeFolderCannotBeCreated(t *testing.T) {
	// A file where the home folder should be: creating a folder beneath it must fail.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(blocker, "home"))
	t.Setenv("USERPROFILE", filepath.Join(blocker, "home"))

	var out, errw bytes.Buffer
	code := Run([]string{"version"}, &out, &errw)
	if code != 0 {
		t.Errorf("exit %d; the command must still run", code)
	}
	if !strings.Contains(errw.String(), "warning: cannot create") {
		t.Errorf("no warning on stderr: %q", errw.String())
	}
	if !strings.HasPrefix(out.String(), "ucr ") {
		t.Errorf("version output missing: %q", out.String())
	}
}
