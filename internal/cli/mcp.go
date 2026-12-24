package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/mcpserver"
	"github.com/zippy1981/ucrecords-go/internal/search"
)

// runMCP serves the database to an MCP client over stdio (ucr mcp). Stdin and stdout carry the
// protocol, so this command never prompts and writes nothing to stdout except protocol messages.
func runMCP(args []string, stderr io.Writer) int {
	flags := newFlagSet("mcp", stderr)
	dbPath := flags.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	ollamaURL := flags.String("ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL),
		"Ollama server for vector and hybrid search")
	model := flags.String("model", envOr("UCR_MODEL", defaultModel), "embedding model name")
	smallModel := flags.String("small-model", envOr("UCR_SMALL_MODEL", defaultSmallModel),
		"the small embedding model, used when the default model is not available and the database has its run")
	noFetch := flags.Bool("no-fetch", false, "never download: not the database, when it is missing or for update_database, and not the helper's model file")
	admin := flags.Bool("admin", false, "also offer minutes_status and get_document")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}

	server := mcpserver.New(mcpserver.Config{
		Version:       Version,
		DBPath:        *dbPath,
		Embed:         embedConfig(flags, *ollamaURL),
		Model:         *model,
		ModelGiven:    flagSet(flags, "model") || os.Getenv("UCR_MODEL") != "",
		SmallModel:    *smallModel,
		Admin:         *admin,
		FetchURL:      fetchURL(*noFetch),
		ModelSource:   modelSource(*noFetch),
		UserAgent:     userAgent(),
		WholeDocument: search.WholeDocumentFromEnv(os.Getenv),
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Run returns once the client disconnects or a signal arrives, but it waits for a tool call that
	// is still running (a download, say). After a signal, give it a moment, then exit.
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, &mcp.StdioTransport{}) }()
	select {
	case err := <-done:
		if err != nil && ctx.Err() == nil {
			return fail(stderr, err)
		}
		return 0
	case <-ctx.Done():
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return 0
	}
}

// fetchURL is where the server downloads the database from, or "" when fetching is off.
func fetchURL(off bool) string {
	if off {
		return ""
	}
	return databaseURL
}
