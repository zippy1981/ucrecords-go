package cli

import (
	"flag"
	"os"
	"path/filepath"

	"github.com/zippy1981/ucrecords-go/internal/embed"
)

// The ucr-embed helper's settings. They are for an installation that keeps the parts in separate
// folders, such as the website's; a release archive or bundle needs neither.
const (
	embedHelperEnv = "UCR_EMBED_HELPER"
	embedModelEnv  = "UCR_EMBED_MODEL"
	// embedHelperOff as the helper's path turns it off.
	embedHelperOff = "off"
	// embedModelName is the helper's model file, under ~/.ucrecords/models.
	embedModelName = "nomic-embed-text-v1.5.f16.gguf"
)

// defaultEmbedModelPath is <home>/.ucrecords/models/<embedModelName>, beside the data folder.
func defaultEmbedModelPath() string {
	return filepath.Join(filepath.Dir(ucrecordsDataDir()), "models", embedModelName)
}

// embedConfig says how to embed a question: with the helper when it is installed, else with the
// Ollama server. Naming a server, by flag or environment, means that server is used.
func embedConfig(flags *flag.FlagSet, ollamaURL string) embed.Config {
	helper := envOr(embedHelperEnv, embed.DefaultHelper())
	if helper == embedHelperOff {
		helper = ""
	}
	return embed.Config{
		OllamaURL:   ollamaURL,
		OllamaGiven: flagSet(flags, "ollama-url") || os.Getenv("UCR_OLLAMA_URL") != "",
		Helper:      helper,
		ModelFile:   envOr(embedModelEnv, defaultEmbedModelPath()),
	}
}
