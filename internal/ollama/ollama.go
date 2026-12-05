// Package ollama embeds a question with the local Ollama server, the same way the Python
// pipeline does, so its vectors line up with the stored chunk embeddings.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// NomicQueryPrefix is the prefix nomic-embed-text expects on a query. It matches
// embedding_query_prefix in union-county-records config.toml.
const NomicQueryPrefix = "search_query: "

// QueryPrefixFor returns the prefix a model expects on a query. The models named in the pipeline's
// config are listed here; any other model takes its query as it is (for example all-MiniLM).
// Matching the pipeline's prefix matters: a wrong prefix ranks every query wrongly.
func QueryPrefixFor(model string) string {
	if strings.HasPrefix(model, "nomic-embed-text") {
		return NomicQueryPrefix
	}
	return ""
}

// Client talks to one Ollama server.
type Client struct {
	BaseURL     string
	Model       string
	QueryPrefix string
	HTTP        *http.Client
}

// New returns a client with a timeout suited to a single short query. The query prefix is the
// model's (see QueryPrefixFor).
func New(baseURL, model string) *Client {
	return &Client{
		BaseURL:     strings.TrimRight(baseURL, "/"),
		Model:       model,
		QueryPrefix: QueryPrefixFor(model),
		HTTP:        &http.Client{Timeout: 60 * time.Second},
	}
}

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Embeddings [][]float64 `json:"embeddings"`
}

// EmbedQuery returns the vector for a question, with the model's query prefix applied.
func (c *Client) EmbedQuery(ctx context.Context, question string) ([]float64, error) {
	body, err := json.Marshal(embedRequest{Model: c.Model, Input: []string{c.QueryPrefix + question}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama at %s: %w (is it running? see the README)", c.BaseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama %s: HTTP %d: %s", c.Model, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out embedResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("ollama: unreadable response: %w", err)
	}
	if len(out.Embeddings) != 1 || len(out.Embeddings[0]) == 0 {
		return nil, fmt.Errorf("ollama returned no vector for the question")
	}
	return out.Embeddings[0], nil
}

type tagsResponse struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

// HasModel reports whether the server has the configured model installed. A name without a tag
// matches its :latest tag. An error means the server could not be asked at all.
func (c *Client) HasModel(ctx context.Context) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/tags", nil)
	if err != nil {
		return false, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("ollama: HTTP %d listing models", resp.StatusCode)
	}
	var tags tagsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tags); err != nil {
		return false, fmt.Errorf("ollama: unreadable model list: %w", err)
	}
	want := c.Model
	if !strings.Contains(want, ":") {
		want += ":latest"
	}
	for _, m := range tags.Models {
		for _, name := range []string{m.Name, m.Model} {
			if name == c.Model || name == want {
				return true, nil
			}
		}
	}
	return false, nil
}

// ModelReason says why the embedding model cannot be used, or returns "" when it can. It asks the
// server once per call; callers that run often should cache the answer.
func ModelReason(ctx context.Context, baseURL, model string) string {
	ok, err := New(baseURL, model).HasModel(ctx)
	switch {
	case err != nil:
		return fmt.Sprintf("no Ollama server at %s", baseURL)
	case !ok:
		return fmt.Sprintf("%s is not installed at %s", model, baseURL)
	}
	return ""
}
