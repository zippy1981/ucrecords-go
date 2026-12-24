package cli

import (
	"os"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/embed/embedtest"
)

// The tests run with a temporary home directory, so ~/.ucrecords is created there and never in
// the real home. os.UserHomeDir reads $HOME on Unix and %USERPROFILE% on Windows.
func TestMain(m *testing.M) {
	embedtest.Main() // plays the ucr-embed helper when a test starts this binary as one
	home, err := os.MkdirTemp("", "ucr-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
