package embed

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The helper protocol: one JSON object per line. ucr writes a request to the helper's stdin and the
// helper answers with one line on stdout. Its log goes to stderr. The helper answers requests until
// stdin closes; ucr sends one and closes it.
//
//	request   {"text":"search_query: bike lane"}
//	reply     {"embedding":[0.01, ...]}   or   {"error":"..."}
//
// The question goes over the pipe, not on the command line, which other users of the machine can read.
//
// The helper is a separate process, not a library, for the website host: it limits each process to
// 1 GiB of address space, and ucr with the model inside does not fit (ucrecords-go#39).

// HelperModel is the one model the helper has, by the name the pipeline gives its embedding run.
const HelperModel = "nomic-embed-text:v1.5"

// helperDims is the length of HelperModel's vectors.
const helperDims = 768

// helperTimeout bounds one question. An answer takes well under a second once the model file is in
// the page cache; a cold read from a slow disk takes longer.
const helperTimeout = 30 * time.Second

// maxReply bounds the reply line: 768 numbers take about 10 KB.
const maxReply = 1 << 20

// slot lets one helper run at a time. Each one maps the 262 MB model, and an MCP client can call
// search several times at once.
var slot = make(chan struct{}, 1)

type helperRequest struct {
	Text string `json:"text"`
}

type helperReply struct {
	Embedding []float64 `json:"embedding"`
	Error     string    `json:"error"`
}

// HelperName is the helper's file name on this platform.
func HelperName() string {
	if runtime.GOOS == "windows" {
		return "ucr-embed.exe"
	}
	return "ucr-embed"
}

// DefaultHelper is the helper beside the running ucr, or "" when there is none.
func DefaultHelper() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	// ucr may be a symlink to the folder it was unpacked in.
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if p := filepath.Join(filepath.Dir(exe), HelperName()); isFile(p) {
		return p
	}
	return ""
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// runHelper starts the helper, sends it one text and returns the vector.
func runHelper(ctx context.Context, helper, modelFile, text string) ([]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, helperTimeout)
	defer cancel()
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	request, err := json.Marshal(helperRequest{Text: text})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, helper, "--model", modelFile)
	cmd.Stdin = bytes.NewReader(append(request, '\n'))
	var stdout limitedBuffer
	stdout.max = maxReply
	var stderr tailBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Kill comes from ctx; WaitDelay stops waiting for pipes a grandchild might still hold.
	cmd.WaitDelay = 2 * time.Second
	hideWindow(cmd)

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("no answer: %w", ctx.Err())
	}
	// The reply explains a failure better than the exit code does, so read it first.
	line, _ := bufio.NewReader(&stdout.buf).ReadBytes('\n')
	var reply helperReply
	parseErr := json.Unmarshal(line, &reply)
	switch {
	case parseErr == nil && reply.Error != "":
		return nil, errors.New(reply.Error)
	case runErr != nil:
		return nil, fmt.Errorf("%w%s", runErr, stderr.suffix())
	case parseErr != nil:
		return nil, fmt.Errorf("unreadable reply: %w%s", parseErr, stderr.suffix())
	}
	if err := checkVector(reply.Embedding); err != nil {
		return nil, err
	}
	return reply.Embedding, nil
}

// checkVector refuses a vector that would rank every passage wrongly.
func checkVector(v []float64) error {
	if len(v) != helperDims {
		return fmt.Errorf("the vector has %d dimensions, want %d", len(v), helperDims)
	}
	var sum float64
	for _, x := range v {
		sum += x * x
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return errors.New("the vector is not usable: its length is zero or not a number")
	}
	return nil
}

// limitedBuffer keeps at most max bytes and fails the write after that.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		return 0, io.ErrShortWrite
	}
	return b.buf.Write(p)
}

// tailBuffer keeps the end of the helper's log, for an error message.
type tailBuffer struct{ tail []byte }

const maxTail = 400

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.tail = append(b.tail, p...)
	if n := len(b.tail) - maxTail; n > 0 {
		b.tail = append([]byte(nil), b.tail[n:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) suffix() string {
	s := strings.TrimSpace(strings.ToValidUTF8(string(b.tail), ""))
	if s == "" {
		return ""
	}
	return ": " + s
}
