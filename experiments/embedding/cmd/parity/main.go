// Command parity checks the pure-Go encoder against the vectors the database already holds. Those
// were made by Ollama's all-minilm from each chunk's text, so cosine similarity near 1 means the
// Go encoder computes the same embedding. Only summary numbers are printed.
package main

import (
	"database/sql"
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"time"

	"github.com/zippy1981/ucrecords-go/experiments/embedding/engine"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

func main() {
	db := flag.String("db", "", "database file (read-only)")
	gguf := flag.String("gguf", "", "all-minilm GGUF file")
	n := flag.Int("n", 200, "chunks to compare")
	verbose := flag.Bool("v", false, "list outliers")
	punct := flag.String("punct", "all", "punctuation rule: all or basic")
	gelu := flag.String("gelu", "erf", "activation: erf or tanh")
	flag.Parse()
	engine.PunctMode = *punct
	engine.GELUMode = *gelu

	enc, err := load(*gguf)
	if err != nil {
		fail(err)
	}
	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()

	rows, err := conn.Query(`SELECT c.id, c.chunk_text, e.embedding FROM chunk_embeddings e
		JOIN embedding_runs r ON r.id = e.embedding_run_id JOIN chunks c ON c.id = e.chunk_id
		WHERE r.model = 'all-minilm' ORDER BY c.id LIMIT ?`, *n)
	if err != nil {
		fail(err)
	}
	defer rows.Close()
	var sims []float64
	var elapsed time.Duration
	for rows.Next() {
		var text string
		var blob []byte
		var id int64
		if err := rows.Scan(&id, &text, &blob); err != nil {
			fail(err)
		}
		stored := fromBlob(blob)
		start := time.Now()
		got := enc.Embed(text)
		elapsed += time.Since(start)
		c := cosine(got, stored)
		sims = append(sims, c)
		if c < 0.999 && *verbose {
			fmt.Printf("outlier chunk=%d cos=%.4f tokens=%d chars=%d\n", id, c, len(enc.Tok.Encode(text, 100000)), len(text))
		}
	}
	if err := rows.Err(); err != nil {
		fail(err)
	}
	sort.Float64s(sims)
	var sum float64
	for _, s := range sims {
		sum += s
	}
	fmt.Printf("chunks=%d\n", len(sims))
	fmt.Printf("cosine min=%.6f p01=%.6f median=%.6f mean=%.6f\n", sims[0], sims[len(sims)/100], sims[len(sims)/2], sum/float64(len(sims)))
	fmt.Printf("encode mean=%.1f ms per chunk\n", float64(elapsed.Milliseconds())/float64(len(sims)))
	_ = sql.ErrNoRows
}

func scanRow(rows *sql.Rows, text *string, blob *[]byte) error {
	return rows.Scan(text, blob)
}

func load(path string) (*engine.Encoder, error) {
	g, err := engine.ReadGGUF(path)
	if err != nil {
		return nil, err
	}
	return engine.NewEncoder(g)
}

func fromBlob(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
