package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func rpcSearch(t *testing.T) (int, string) {
	t.Helper()
	var out, errw bytes.Buffer
	stdin := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane"}}` + "\n")
	code := runRPC([]string{"--db", storetest.New(t), "--ollama-url", closedOllama(t)}, stdin, &out, &errw)
	if !strings.Contains(out.String(), `"result"`) {
		t.Fatalf("no result: stdout %q stderr %q", out.String(), errw.String())
	}
	return code, errw.String()
}

func TestRPCWritesNoProfileWithoutTheVariable(t *testing.T) {
	t.Setenv(ProfileDirEnv, "")
	if p := startProfile("rpc", &bytes.Buffer{}); p != nil {
		t.Fatal("profiling started without UCR_PROFILE_DIR")
	}
	if code, _ := rpcSearch(t); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestRPCWritesProfilesAndASummary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ProfileDirEnv, dir)
	t.Setenv("MALLOC_ARENA_MAX", "1")
	defer func(rate int) { runtime.MemProfileRate = rate }(runtime.MemProfileRate)

	if code, stderr := rpcSearch(t); code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}

	for _, pattern := range []string{"ucr-rpc-*.cpu.pprof", "ucr-rpc-*.allocs.pprof"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		if len(matches) != 1 {
			t.Fatalf("%s: %d files, want 1", pattern, len(matches))
		}
		data, err := os.ReadFile(matches[0])
		if err != nil || len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
			t.Errorf("%s is not a gzipped pprof profile", matches[0])
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "ucr-rpc-*.json"))
	if len(matches) != 1 {
		t.Fatalf("summaries: %d, want 1", len(matches))
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var s ProfileSummary
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("summary is not JSON: %v", err)
	}
	if s.Command != "rpc" || s.ExitCode != 0 || s.WallSeconds <= 0 || s.GOMAXPROCS < 1 {
		t.Errorf("summary = %+v", s)
	}
	if len(s.ProfileFiles) != 2 {
		t.Errorf("profile_files = %v", s.ProfileFiles)
	}
	if s.Env["MALLOC_ARENA_MAX"] != "1" {
		t.Errorf("env = %v, want MALLOC_ARENA_MAX recorded", s.Env)
	}
	if runtime.GOOS == "linux" && (s.ProcStatus["VmPeak"] == 0 || s.Threads == 0) {
		t.Errorf("linux summary has no /proc data: %v threads %d", s.ProcStatus, s.Threads)
	}
	if strings.Contains(string(data), "bike lane") {
		t.Error("the summary holds the request text")
	}
}

func TestRPCStillAnswersWhenTheProfileDirectoryIsMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	t.Setenv(ProfileDirEnv, missing)
	code, stderr := rpcSearch(t)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(stderr, "not a directory; not profiling") {
		t.Errorf("stderr = %q", stderr)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("the profile directory was created")
	}
}
