// Command evaldense runs the meaning-based held-out queries against one chunk set, three ways:
// dense (cosine over the stored vectors of one model, query embedded by Ollama), keyword (FTS5), and
// hybrid (reciprocal rank fusion, k = 60, of the top 200 of each). It reports document-level recall at
// 10, MRR at 10, and latency split into embedding and scan. Nothing from the chunk text is printed.
package main

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/experiments/embedding/engine"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

type query struct {
	ChunkSet string `json:"chunk_set"`
	ChunkID  int64  `json:"chunk_id"`
	Doc      string `json:"doc"`
	Query    string `json:"query"`
}

type corpus struct {
	ids []int64
	dim int
	v   []float32 // row-major, normalised
}

func main() {
	db := flag.String("db", "", "database file (read-only)")
	in := flag.String("queries", "", "held-out queries, JSON lines")
	set := flag.Int("set", 1, "chunk set: 1 = minilm-256, 2 = nomic-1200")
	model := flag.String("model", "all-minilm", "embedding model name (stored run and Ollama)")
	mode := flag.String("mode", "dense", "dense, keyword or hybrid")
	ollama := flag.String("ollama", "http://127.0.0.1:11434", "Ollama base URL")
	gguf := flag.String("gguf", "", "embed queries with the pure-Go encoder from this GGUF file, not Ollama")
	flag.Parse()
	var goEnc *engine.Encoder
	if *gguf != "" {
		g, err := engine.ReadGGUF(*gguf)
		if err != nil {
			fail(err)
		}
		if goEnc, err = engine.NewEncoder(g); err != nil {
			fail(err)
		}
	}

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	qs, err := load(*in, *set)
	if err != nil {
		fail(err)
	}
	docOf, err := docs(conn, *set)
	if err != nil {
		fail(err)
	}
	prefix, err := queryPrefix(conn, *model)
	if err != nil {
		fail(err)
	}
	c, err := corpusFor(conn, *set, *model)
	if err != nil {
		fail(err)
	}
	fmt.Fprintf(os.Stderr, "queries=%d vectors=%d dim=%d model=%s prefix=%q\n", len(qs), len(c.ids), c.dim, *model, prefix)

	var recall, mrr float64
	var lat, embedT, scanT []time.Duration
	for _, q := range qs {
		start := time.Now()
		var dense []int64
		var eT, sT time.Duration
		if *mode == "dense" || *mode == "hybrid" {
			t := time.Now()
			var vec []float32
			var err error
			if goEnc != nil {
				vec = goEnc.Embed(prefix + q.Query)
			} else {
				vec, err = embed(*ollama, *model, prefix+q.Query)
				if err != nil {
					fail(err)
				}
			}
			eT = time.Since(t)
			t = time.Now()
			dense = topK(c, normalise(vec), 200)
			sT = time.Since(t)
		}
		var kw []int64
		if *mode == "keyword" || *mode == "hybrid" {
			kw, err = keywordChunks(conn, *set, q.Query, 200)
			if err != nil {
				fail(err)
			}
		}
		var ranked []int64
		switch *mode {
		case "dense":
			ranked = dense
		case "keyword":
			ranked = kw
		case "hybrid":
			ranked = fuse(kw, dense)
		}
		lat = append(lat, time.Since(start))
		embedT = append(embedT, eT)
		scanT = append(scanT, sT)
		r, rr := score(ranked, docOf, q.Doc)
		recall += r
		mrr += rr
	}
	n := float64(len(qs))
	fmt.Printf("set=%d model=%s mode=%s queries=%d doc_recall@10=%.3f mrr@10=%.3f p50=%s p95=%s embed_p50=%s scan_p50=%s\n",
		*set, *model, *mode, len(qs), recall/n, mrr/n, pct(lat, .5), pct(lat, .95), pct(embedT, .5), pct(scanT, .5))
}

// topK returns the chunk ids of the k highest cosines, best first.
func topK(c *corpus, q []float32, k int) []int64 {
	type sc struct {
		i int
		s float32
	}
	best := make([]sc, 0, k+1)
	for r := range c.ids {
		row := c.v[r*c.dim : (r+1)*c.dim]
		var s float32
		for j, x := range row {
			s += q[j] * x
		}
		if len(best) < k || s > best[len(best)-1].s {
			best = append(best, sc{r, s})
			sort.Slice(best, func(a, b int) bool { return best[a].s > best[b].s })
			if len(best) > k {
				best = best[:k]
			}
		}
	}
	out := make([]int64, len(best))
	for i, b := range best {
		out[i] = c.ids[b.i]
	}
	return out
}

// fuse is reciprocal rank fusion with k = 60 over two chunk rankings.
func fuse(a, b []int64) []int64 {
	score := map[int64]float64{}
	for _, list := range [][]int64{a, b} {
		for i, id := range list {
			score[id] += 1 / float64(60+i+1)
		}
	}
	out := make([]int64, 0, len(score))
	for id := range score {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if score[out[i]] != score[out[j]] {
			return score[out[i]] > score[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// score returns document-level recall at 10 and reciprocal rank at 10 for the wanted document.
func score(ranked []int64, docOf map[int64]string, want string) (float64, float64) {
	seen := map[string]bool{}
	rank := 0
	for _, id := range ranked {
		d := docOf[id]
		if seen[d] {
			continue
		}
		seen[d] = true
		rank++
		if rank > 10 {
			break
		}
		if d == want {
			return 1, 1 / float64(rank)
		}
	}
	return 0, 0
}

func corpusFor(conn *sql.DB, set int, model string) (*corpus, error) {
	rows, err := conn.Query(`SELECT e.chunk_id, e.embedding FROM chunk_embeddings e
		JOIN embedding_runs r ON r.id = e.embedding_run_id JOIN chunks c ON c.id = e.chunk_id
		WHERE r.model = ? AND c.chunk_set_id = ? ORDER BY e.chunk_id`, model, set)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := &corpus{}
	for rows.Next() {
		var id int64
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		n := len(blob) / 4
		if c.dim == 0 {
			c.dim = n
		}
		v := make([]float32, n)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
		}
		c.ids = append(c.ids, id)
		c.v = append(c.v, normalise(v)...)
	}
	return c, rows.Err()
}

func docs(conn *sql.DB, set int) (map[int64]string, error) {
	rows, err := conn.Query(`SELECT c.id, d.sha256 FROM chunks c JOIN documents d ON d.id = c.document_id WHERE c.chunk_set_id = ?`, set)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var sha string
		if err := rows.Scan(&id, &sha); err != nil {
			return nil, err
		}
		out[id] = sha
	}
	return out, rows.Err()
}

func queryPrefix(conn *sql.DB, model string) (string, error) {
	var p string
	err := conn.QueryRow(`SELECT query_prefix FROM embedding_runs WHERE model = ?`, model).Scan(&p)
	return p, err
}

// keywordChunks is the FTS5 keyword ranking of the chunk set (the same query shape as ask).
func keywordChunks(conn *sql.DB, set int, text string, limit int) ([]int64, error) {
	words := strings.Fields(text)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, "") + `"`
	}
	rows, err := conn.Query(`SELECT c.id FROM chunks_fts f JOIN chunks c ON c.id = f.rowid
		WHERE chunks_fts MATCH ? AND c.chunk_set_id = ? ORDER BY bm25(chunks_fts) LIMIT ?`,
		strings.Join(words, " OR "), set, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// embed asks Ollama for one embedding, the same call the tool makes.
func embed(base, model, text string) ([]float32, error) {
	body, _ := json.Marshal(map[string]any{"model": model, "input": text})
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Post(base+"/api/embed", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Embeddings) == 0 {
		return nil, fmt.Errorf("embed: %s", strings.TrimSpace(string(raw)))
	}
	return out.Embeddings[0], nil
}

func normalise(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	s := float32(1 / math.Sqrt(n))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * s
	}
	return out
}

func load(path string, set int) ([]query, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	name := map[int]string{1: "minilm-256", 2: "nomic-1200"}[set]
	var out []query
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var q query
		if err := json.Unmarshal(sc.Bytes(), &q); err != nil {
			return nil, err
		}
		if q.ChunkSet == name {
			out = append(out, q)
		}
	}
	return out, sc.Err()
}

func pct(d []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(p*float64(len(s)-1))].Round(time.Millisecond)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
