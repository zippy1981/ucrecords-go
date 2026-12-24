// Package embedtest is a stand-in for the ucr-embed helper. The test binary plays the helper: a
// package's TestMain calls Main first, and Helper returns a Config that runs the test binary itself.
// No test needs the real helper, its model or a network.
package embedtest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/embed"
)

const behaviourVariable = "UCR_EMBEDTEST_BEHAVIOUR"

// Behaviours of the stand-in.
const (
	OK        = "ok"         // the 768-dimension vector (1, 0, 0, ...)
	EchoArgs  = "echo-args"  // an error reply holding the arguments and the text it was sent
	ErrorLine = "error-line" // an error reply, exit 0
	Crash     = "crash"      // a line on stderr, no reply, exit 3
	Garbage   = "garbage"    // a reply that is not JSON
	Short     = "short"      // a vector of 3 dimensions
	Zero      = "zero"       // a vector of zeros
	Flood     = "flood"      // more output than any reply
	Hang      = "hang"       // never answers
)

// Main plays the helper and exits when this process was started as one. Otherwise it returns.
func Main() {
	behaviour := os.Getenv(behaviourVariable)
	if behaviour == "" || len(os.Args) < 2 || os.Args[1] != "--model" {
		return
	}
	line, _ := bufio.NewReader(os.Stdin).ReadBytes('\n')
	var request struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(line, &request)
	reply := func(v any) {
		_ = json.NewEncoder(os.Stdout).Encode(v)
		os.Exit(0)
	}
	vector := make([]float64, 768)
	switch behaviour {
	case OK:
		vector[0] = 1
		reply(map[string]any{"embedding": vector})
	case EchoArgs:
		reply(map[string]string{"error": fmt.Sprintf("args=%q text=%q", os.Args[1:], request.Text)})
	case ErrorLine:
		reply(map[string]string{"error": "the text is empty"})
	case Garbage:
		fmt.Println("not json")
	case Short:
		reply(map[string]any{"embedding": []float64{1, 0, 0}})
	case Zero:
		reply(map[string]any{"embedding": vector})
	case Flood:
		fmt.Print(strings.Repeat("x", 4<<20))
	case Hang:
		time.Sleep(time.Minute)
	case Crash:
		fmt.Fprintln(os.Stderr, "cannot map the model")
		os.Exit(3)
	}
	os.Exit(0)
}

// Helper returns a config whose helper is this test binary, with the given behaviour, and an
// Ollama address where nothing answers. The test's package must call Main in its TestMain.
func Helper(t testing.TB, behaviour string) embed.Config {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(behaviourVariable, behaviour)
	modelFile := filepath.Join(t.TempDir(), "model.gguf")
	if err := os.WriteFile(modelFile, []byte("not a real model"), 0o600); err != nil {
		t.Fatal(err)
	}
	return embed.Config{OllamaURL: "http://127.0.0.1:1", Helper: exe, ModelFile: modelFile}
}
