package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/zippy1981/ucrecords-go/internal/embed"
)

// embedModelSource is the helper's model file. A variable so tests can point it at a local server.
var embedModelSource = embed.HelperModelSource

// runModel downloads the ucr-embed helper's model file (ucr model).
func runModel(args []string, stdout, stderr io.Writer) int {
	flags := newFlagSet("model", stderr)
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}
	target := envOr(embedModelEnv, defaultEmbedModelPath())
	fetched, err := embed.FetchModel(context.Background(), embedModelSource, target, userAgent(), stderr)
	if err != nil {
		return fail(stderr, err)
	}
	if fetched {
		fmt.Fprintf(stdout, "saved %s (%d MB, checksum verified)\n", target, embedModelSource.Size>>20)
	} else {
		fmt.Fprintf(stdout, "%s is already there, checksum verified\n", target)
	}
	return 0
}

// modelSource is where the server downloads the helper's model file from, or empty when fetching is off.
func modelSource(off bool) embed.ModelSource {
	if off {
		return embed.ModelSource{}
	}
	return embedModelSource
}
