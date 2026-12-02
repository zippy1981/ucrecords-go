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

// QueryPrefix is the prefix nomic-embed-text expects on a query. It matches
// embedding_query_prefix in union-county-records config.toml. Other models need another value.
const QueryPrefix = "search_query: "

// Client talks to one Ollama server.
type Client struct {
	BaseURL string
	Model   string
	HTTP    *http.Client
}

// New returns a client with a timeout suited to a single short query.
func New(baseURL, model string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Model:   model,
		HTTP:    &http.Client{Timeout: 60 * time.Second},
	}
}

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Embeddings [][]float64 `json:"embeddings"`
}

// EmbedQuery returns the vector for a question, with the query prefix applied.
func (c *Client) EmbedQuery(ctx context.Context, question string) ([]float64, error) {
	body, err := json.Marshal(embedRequest{Model: c.Model, Input: []string{QueryPrefix + question}})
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
