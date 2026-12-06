package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zippy1981/ucrecords-go/internal/mcpserver"
)

// runMCP serves the database to an MCP client over stdio (ucr mcp). Stdin and stdout carry the
// protocol, so this command never prompts and writes nothing to stdout except protocol messages.
func runMCP(args []string, stderr io.Writer) int {
	flags := newFlagSet("mcp", stderr)
	dbPath := flags.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	sources := flags.String("sources", envOr("UCR_SOURCES", defaultSources), "path to sources.yaml")
	ollamaURL := flags.String("ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL),
		"Ollama server for vector and hybrid search")
	model := flags.String("model", envOr("UCR_MODEL", defaultModel), "embedding model name")
	smallModel := flags.String("small-model", envOr("UCR_SMALL_MODEL", defaultSmallModel),
		"the small embedding model, used when the default model is not available and the database has its run")
	admin := flags.Bool("admin", false, "also offer minutes_status and get_document")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}

	server := mcpserver.New(mcpserver.Config{
		Version:     Version,
		DBPath:      *dbPath,
		SourcesPath: *sources,
		OllamaURL:   *ollamaURL,
		Model:       *model,
		ModelGiven:  flagSet(flags, "model") || os.Getenv("UCR_MODEL") != "",
		SmallModel:  *smallModel,
		Admin:       *admin,
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return fail(stderr, err)
	}
	return 0
}
