package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"
)

// desktopServerName is the name of the entry this command writes under mcpServers.
const desktopServerName = "ucrecords"

// desktopConfigPath is where Claude Desktop keeps its configuration, on each platform. The path is
// the one Claude's help article gives for the Edit Config button. On Windows it is under %APPDATA%.
func desktopConfigPath(goos, home, appdata string) (string, error) {
	switch goos {
	case "linux":
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json"), nil
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), nil
	case "windows":
		if appdata == "" {
			return "", errors.New("APPDATA is not set")
		}
		return filepath.Join(appdata, "Claude", "claude_desktop_config.json"), nil
	}
	return "", fmt.Errorf("no Claude Desktop configuration path is known for %s", goos)
}

// desiredServer is the entry that starts this binary as a server.
func desiredServer(command string) map[string]any {
	return map[string]any{"command": command, "args": []any{"mcp"}}
}

// mergeServer returns the configuration with mcpServers.ucrecords set, and whether it changed.
func mergeServer(config map[string]any, command string) (map[string]any, bool) {
	servers, _ := config["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	want := desiredServer(command)
	if reflect.DeepEqual(servers[desktopServerName], want) {
		return config, false
	}
	out := make(map[string]any, len(config)+1)
	for k, v := range config {
		out[k] = v
	}
	merged := make(map[string]any, len(servers)+1)
	for k, v := range servers {
		merged[k] = v
	}
	merged[desktopServerName] = want
	out["mcpServers"] = merged
	return out, true
}

func runClaudeDesktop(args []string, stdout, stderr io.Writer) int {
	flags := newFlagSet("claude-desktop", stderr)
	write := flags.Bool("write", false, "write the change (a dry run without it)")
	configPath := flags.String("config", "", "the Claude Desktop configuration file (default: the platform's)")
	command := flags.String("command", "", "the ucr executable to start (default: this one)")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}

	path := *configPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(stderr, err)
		}
		if path, err = desktopConfigPath(runtime.GOOS, home, os.Getenv("APPDATA")); err != nil {
			return fail(stderr, err)
		}
	}
	exe := *command
	if exe == "" {
		self, err := os.Executable()
		if err != nil {
			return fail(stderr, err)
		}
		if exe, err = filepath.Abs(self); err != nil {
			return fail(stderr, err)
		}
	}

	config := map[string]any{}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// No file yet: it is created on --write.
	case err != nil:
		return fail(stderr, err)
	default:
		if err := json.Unmarshal(raw, &config); err != nil {
			return fail(stderr, fmt.Errorf("%s is not a JSON object (%v); it was not changed", path, err))
		}
	}

	merged, changed := mergeServer(config, exe)
	if !changed {
		fmt.Fprintf(stdout, "%s already starts ucr as %s; nothing to change\n", path, desktopServerName)
		return 0
	}
	fmt.Fprintf(stdout, "%s: set mcpServers.%s to start %s mcp\n", path, desktopServerName, exe)
	fmt.Fprintln(stdout, "If the extension from the .mcpb file is also installed, remove one of the two: both would run a server.")
	if !*write {
		fmt.Fprintln(stdout, "dry run: nothing written. Run again with --write to make the change.")
		return 0
	}

	if len(raw) > 0 {
		backup := fmt.Sprintf("%s.bak-%s", path, time.Now().UTC().Format("20060102T150405Z"))
		if err := os.WriteFile(backup, raw, 0o600); err != nil {
			return fail(stderr, fmt.Errorf("back up %s: %w", path, err))
		}
		fmt.Fprintf(stdout, "backed up the previous file to %s\n", backup)
	}
	if err := writeJSONAtomic(path, merged); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "wrote %s. Restart Claude Desktop to start ucrecords.\n", path)
	return 0
}

// writeJSONAtomic writes v as indented JSON to path, through a temporary file, so a failure never
// leaves a partly written configuration.
func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
