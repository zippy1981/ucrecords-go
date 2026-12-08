// Command evalkw runs experiment 1: keyword search (FTS5, BM25) on the chunk set, over the held-out
// query set, and reports document-level recall@10, MRR@10 and latency. No model is used.
package main

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

type query struct {
	ChunkSet string `json:"chunk_set"`
	ChunkID  int64  `json:"chunk_id"`
	Doc      string `json:"doc"`
	Query    string `json:"query"`
}

func main() {
	db := flag.String("db", "", "database file (read-only)")
	in := flag.String("queries", "", "held-out queries, JSON lines")
	set := flag.Int("set", 1, "chunk set to search (1 = minilm-256, 2 = nomic-1200)")
	flag.Parse()

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	qs, err := load(*in, *set)
	if err != nil {
		fail(err)
	}

	var recall, mrr float64
	var lat []time.Duration
	for _, q := range qs {
		start := time.Now()
		docs, err := keywordDocs(conn, *set, q.Query, 10)
		lat = append(lat, time.Since(start))
		if err != nil {
			fail(err)
		}
		r, rr := score(docs, q.Doc)
		recall += r
		mrr += rr
	}
	n := float64(len(qs))
	fmt.Printf("keyword set=%d queries=%d doc_recall@10=%.3f mrr@10=%.3f p50=%s p95=%s\n",
		*set, len(qs), recall/n, mrr/n, pct(lat, 0.5), pct(lat, 0.95))
}

// keywordDocs returns the documents of the best chunks for the query, best first, without repeats.
// The query terms are OR-ed, each quoted, so FTS5 reads them as words.
func keywordDocs(conn *sql.DB, set int, text string, limit int) ([]string, error) {
	terms := strings.Fields(text)
	for i, t := range terms {
		terms[i] = `"` + strings.ReplaceAll(t, `"`, "") + `"`
	}
	match := strings.Join(terms, " OR ")
	rows, err := conn.Query(`SELECT d.sha256 FROM chunks_fts f
		JOIN chunks c ON c.id = f.rowid JOIN documents d ON d.id = c.document_id
		WHERE chunks_fts MATCH ? AND c.chunk_set_id = ?
		ORDER BY bm25(chunks_fts) LIMIT 200`, match, set)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		if !seen[sha] {
			seen[sha] = true
			out = append(out, sha)
			if len(out) == limit {
				break
			}
		}
	}
	return out, rows.Err()
}

func score(docs []string, want string) (recall, mrr float64) {
	for i, d := range docs {
		if d == want {
			return 1, 1 / float64(i+1)
		}
	}
	return 0, 0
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
	return s[int(p*float64(len(s)-1))]
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
