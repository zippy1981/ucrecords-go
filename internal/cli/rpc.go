package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/zippy1981/ucrecords-go/internal/mcpserver"
	"github.com/zippy1981/ucrecords-go/internal/search"
)

// runRPC answers JSON-RPC requests, one per line, on stdin and stdout (ucr rpc). It is the
// transport for a web app or a script that calls the read-only tools without an MCP client. It
// never downloads the database: a missing database is an error that says to run `ucr update`.
func runRPC(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlagSet("rpc", stderr)
	dbPath := flags.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	ollamaURL := flags.String("ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL),
		"Ollama server for vector and hybrid search; without one, search falls back to keyword")
	model := flags.String("model", envOr("UCR_MODEL", defaultModel), "embedding model name")
	smallModel := flags.String("small-model", envOr("UCR_SMALL_MODEL", defaultSmallModel),
		"the small embedding model, used when the default model is not available and the database has its run")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}

	cfg := mcpserver.Config{
		Version:       Version,
		DBPath:        *dbPath,
		Embed:         embedConfig(flags, *ollamaURL),
		Model:         *model,
		ModelGiven:    flagSet(flags, "model") || os.Getenv("UCR_MODEL") != "",
		SmallModel:    *smallModel,
		WholeDocument: search.WholeDocumentFromEnv(os.Getenv),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	prof := startProfile("rpc", stderr) // only when UCR_PROFILE_DIR is set; see profile.go
	code := 0
	if err := mcpserver.ServeJSON(ctx, cfg, stdin, stdout); err != nil {
		code = fail(stderr, err)
	}
	prof.stop(code)
	return code
}
