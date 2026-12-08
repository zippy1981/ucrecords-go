// Command mkqueries writes a held-out query set for the embedding experiments. For each sampled
// chunk, a local Ollama model writes one search query a resident might type to find that chunk.
// The source document is the answer key. Output is JSON lines: ids, the government slug and the
// query text. Nothing from the chunk text itself is written out.
package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

func main() {
	db := flag.String("db", "", "database file (read-only)")
	out := flag.String("out", "queries.jsonl", "output JSON lines")
	n := flag.Int("n", 100, "queries per chunk set")
	model := flag.String("model", "qwen3.5:4b", "Ollama model that writes the queries")
	ollama := flag.String("ollama", "http://127.0.0.1:11434", "Ollama base URL")
	seed := flag.Int64("seed", 20261206, "sampling seed")
	maxChars = flag.Int("maxchars", 600, "passage characters sent to the model")
	flag.Parse()

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	rng := rand.New(rand.NewSource(*seed))
	w, err := os.Create(*out)
	if err != nil {
		fail(err)
	}
	defer w.Close()
	enc := json.NewEncoder(w)
	for _, set := range []struct {
		id   int
		name string
		only string // restrict to chunks with an embedding in this run ("" = all)
	}{
		{1, "minilm-256", ""},
		{2, "nomic-1200", "nomic-embed-text:v1.5"},
	} {
		rows, err := sample(conn, set.id, set.only, *n*3)
		if err != nil {
			fail(err)
		}
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		done := 0
		for _, r := range rows {
			if done == *n {
				break
			}
			q, err := writeQuery(*ollama, *model, r.text)
			if err != nil || len(q) < 8 || len(q) > 200 {
				continue
			}
			done++
			if err := enc.Encode(map[string]any{"chunk_set": set.name, "chunk_id": r.id, "doc": r.doc,
				"government": r.gov, "query": q}); err != nil {
				fail(err)
			}
		}
		fmt.Fprintf(os.Stderr, "%s: %d queries\n", set.name, done)
	}
}

type sampled struct {
	id   int64
	doc  string
	gov  string
	text string
}

func sample(conn *sql.DB, set int, only string, limit int) ([]sampled, error) {
	q := `SELECT c.id, d.sha256, g.slug, c.chunk_text FROM chunks c
		JOIN documents d ON d.id = c.document_id JOIN governments g ON g.id = d.government_id
		WHERE c.chunk_set_id = ?`
	args := []any{set}
	if only != "" {
		q += ` AND c.id IN (SELECT e.chunk_id FROM chunk_embeddings e JOIN embedding_runs r ON r.id = e.embedding_run_id WHERE r.model = ?)`
		args = append(args, only)
	}
	q += ` ORDER BY RANDOM() LIMIT ?`
	args = append(args, limit)
	rows, err := conn.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sampled
	for rows.Next() {
		var s sampled
		if err := rows.Scan(&s.id, &s.doc, &s.gov, &s.text); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

var maxChars *int

func writeQuery(base, model, passage string) (string, error) {
	if len(passage) > *maxChars {
		passage = passage[:*maxChars]
	}
	prompt := "Here is an excerpt from a public record of a New Jersey town meeting.\n\n" + passage +
		"\n\nWrite one short question that a resident might type into a search box to find this excerpt. " +
		"Use everyday words, not the exact wording of the excerpt. Output only the question."
	body, _ := json.Marshal(map[string]any{"model": model, "prompt": prompt, "stream": false,
		"think": false, "options": map[string]any{"num_predict": 60, "temperature": 0.7}})
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Post(base+"/api/generate", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		Response string `json:"response"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return strings.Trim(strings.TrimSpace(out.Response), `"`), nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
