package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopConfigPathPerPlatform(t *testing.T) {
	cases := map[string]string{
		"linux":   filepath.Join("/h", ".config", "Claude", "claude_desktop_config.json"),
		"darwin":  filepath.Join("/h", "Library", "Application Support", "Claude", "claude_desktop_config.json"),
		"windows": filepath.Join("C:\\Users\\me\\AppData\\Roaming", "Claude", "claude_desktop_config.json"),
	}
	for goos, want := range cases {
		got, err := desktopConfigPath(goos, "/h", "C:\\Users\\me\\AppData\\Roaming")
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", goos, got, err, want)
		}
	}
	if _, err := desktopConfigPath("windows", "/h", ""); err == nil {
		t.Error("windows without APPDATA was accepted")
	}
	if _, err := desktopConfigPath("plan9", "/h", ""); err == nil {
		t.Error("an unknown platform was accepted")
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDesktopDryRunWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude_desktop_config.json")
	var out, errw bytes.Buffer
	if code := runClaudeDesktop([]string{"--config", path, "--command", "/opt/ucr"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a dry run created the file")
	}
	if !strings.Contains(out.String(), "dry run") {
		t.Errorf("no dry-run notice: %q", out.String())
	}
}

func TestDesktopWriteKeepsOtherServersAndBacksUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude_desktop_config.json")
	original := `{"theme":"dark","mcpServers":{"other":{"command":"/bin/other","args":["x"]}}}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if code := runClaudeDesktop([]string{"--config", path, "--command", "/opt/ucr", "--write"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	got := readJSON(t, path)
	if got["theme"] != "dark" {
		t.Errorf("other keys were lost: %v", got)
	}
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Error("another server was removed")
	}
	mine := servers[desktopServerName].(map[string]any)
	if mine["command"] != "/opt/ucr" || mine["args"].([]any)[0] != "mcp" {
		t.Errorf("entry = %v", mine)
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want one", backups)
	}
	if raw, _ := os.ReadFile(backups[0]); string(raw) != original {
		t.Error("the backup is not the original file")
	}
}

func TestDesktopRunningTwiceChangesNothingTheSecondTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude_desktop_config.json")
	args := []string{"--config", path, "--command", "/opt/ucr", "--write"}
	var out, errw bytes.Buffer
	if code := runClaudeDesktop(args, &out, &errw); code != 0 {
		t.Fatal(errw.String())
	}
	first, _ := os.ReadFile(path)
	out.Reset()
	if code := runClaudeDesktop(args, &out, &errw); code != 0 {
		t.Fatal(errw.String())
	}
	second, _ := os.ReadFile(path)
	if !bytes.Equal(first, second) {
		t.Error("a second run changed the file")
	}
	if !strings.Contains(out.String(), "nothing to change") {
		t.Errorf("no idempotence message: %q", out.String())
	}
	if backups, _ := filepath.Glob(path + ".bak-*"); len(backups) != 0 {
		t.Errorf("a no-op run made backups: %v", backups)
	}
}

func TestDesktopRefusesAFileThatIsNotJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude_desktop_config.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if code := runClaudeDesktop([]string{"--config", path, "--command", "/opt/ucr", "--write"}, &out, &errw); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{not json" {
		t.Error("a broken file was changed")
	}
}
