// Package embed turns a question into a vector, for vector and hybrid search. It has two backends:
//
//   - the helper, ucr-embed: a small llama.cpp program that ucr starts for one question and talks to
//     over its stdin and stdout (see helper.go). It needs no server;
//   - an Ollama server (package ollama).
//
// The helper is used when it is installed with its model file, and Ollama otherwise. An Ollama server
// the user named is always the one used. Both run the same weights, so their vectors line up with
// the stored chunk embeddings.
package embed

import (
	"context"
	"fmt"

	"github.com/zippy1981/ucrecords-go/internal/ollama"
)

// Config says which backends there are.
type Config struct {
	OllamaURL string
	// OllamaGiven is true when the user named the Ollama server. The helper is then not used.
	OllamaGiven bool
	// Helper is the path of the ucr-embed program, or "" for none.
	Helper string
	// ModelFile is the path of the helper's model file.
	ModelFile string
}

// HelperReady reports whether the helper would embed a question for this model: it is installed,
// its model file is there, it has the model, and no Ollama server was named.
func (c Config) HelperReady(model string) bool {
	return !c.OllamaGiven && c.helperProblem(model) == ""
}

// helperProblem says why the helper cannot embed for this model, or "" when it can.
func (c Config) helperProblem(model string) string {
	switch {
	case c.Helper == "" || !isFile(c.Helper):
		return "the ucr-embed helper is not installed"
	case model != HelperModel:
		return "the ucr-embed helper does not have " + model
	case !isFile(c.ModelFile):
		return "the ucr-embed helper's model file is missing: " + c.ModelFile + " (`ucr model` downloads it)"
	}
	return ""
}

// ModelMissing reports whether the helper needs only its model file to embed for this model.
func (c Config) ModelMissing(model string) bool {
	return !c.OllamaGiven && model == HelperModel && c.Helper != "" && isFile(c.Helper) && !isFile(c.ModelFile)
}

// ModelReason says why no backend can embed for this model, or returns "" when one can. It asks the
// Ollama server only when the helper cannot be used.
func (c Config) ModelReason(ctx context.Context, model string) string {
	if c.HelperReady(model) {
		return ""
	}
	reason := ollama.ModelReason(ctx, c.OllamaURL, model)
	if reason == "" {
		return ""
	}
	// An installed helper that is missing only its model is worth saying: it is one step from working.
	if c.ModelMissing(model) {
		return c.helperProblem(model) + "; " + reason
	}
	return reason
}

// Query returns the vector for a question, with the model's query prefix applied.
func (c Config) Query(ctx context.Context, model, question string) ([]float64, error) {
	if !c.HelperReady(model) {
		return ollama.New(c.OllamaURL, model).EmbedQuery(ctx, question)
	}
	vec, err := runHelper(ctx, c.Helper, c.ModelFile, ollama.QueryPrefixFor(model)+question)
	if err != nil {
		return nil, fmt.Errorf("ucr-embed: %w", err)
	}
	return vec, nil
}
