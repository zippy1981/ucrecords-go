// Command ret measures what the pure-Go encoder changes in retrieval, and what int8 storage of the
// stored vectors changes. It needs no Ollama: the reference query is the stored vector of a chunk;
// the candidate query is the Go encoder run on the same chunk text. Both search every stored
// all-minilm vector by brute force. Only summary numbers are printed.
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

type corpus struct {
	ids []int64
	dim int
	f32 []float32 // row-major, normalised
	i8  []int8    // row-major, per-row symmetric scale
	scl []float32 // per-row scale
}

func main() {
	db := flag.String("db", "", "database file (read-only)")
	gguf := flag.String("gguf", "", "all-minilm GGUF file")
	nq := flag.Int("q", 60, "query chunks")
	flag.Parse()

	enc, err := load(*gguf)
	if err != nil {
		fail(err)
	}
	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	c, err := readCorpus(conn)
	if err != nil {
		fail(err)
	}
	fmt.Printf("corpus vectors=%d dim=%d f32_MB=%d int8_MB=%d\n", len(c.ids), c.dim,
		len(c.f32)*4>>20, (len(c.i8)+len(c.scl)*4)>>20)

	// Queries: every (len/q)th chunk, so the sample spreads over the corpus.
	step := len(c.ids) / *nq
	var overlapGo, overlapI8, srcGo, srcI8, srcRef float64
	var tRef, tGo, tI8 time.Duration
	var nDone float64
	for k := 0; k < *nq; k++ {
		qi := k * step
		id := c.ids[qi]
		var text string
		if err := conn.QueryRow(`SELECT chunk_text FROM chunks WHERE id = ?`, id).Scan(&text); err != nil {
			fail(err)
		}
		refVec := c.f32[qi*c.dim : (qi+1)*c.dim]

		t := time.Now()
		refTop := topK(c, refVec, 10, false)
		tRef += time.Since(t)

		goVec := normalise(enc.Embed(text))
		t = time.Now()
		goTop := topK(c, goVec, 10, false)
		tGo += time.Since(t)

		t = time.Now()
		i8Top := topK(c, refVec, 10, true)
		tI8 += time.Since(t)

		overlapGo += overlap(refTop, goTop)
		overlapI8 += overlap(refTop, i8Top)
		srcRef += hit(c, refTop, id)
		srcGo += hit(c, goTop, id)
		srcI8 += hit(c, i8Top, id)
		nDone++
	}
	fmt.Printf("queries=%d\n", int(nDone))
	fmt.Printf("top10 overlap: go-encoder vs stored=%.3f   int8 vs f32 (same query)=%.3f\n",
		overlapGo/nDone, overlapI8/nDone)
	fmt.Printf("source chunk in top10: f32 stored=%.3f  go-encoder=%.3f  int8=%.3f\n",
		srcRef/nDone, srcGo/nDone, srcI8/nDone)
	fmt.Printf("scan latency per query: f32=%s int8=%s (n=%d vectors)\n",
		tRef/time.Duration(nDone), tI8/time.Duration(nDone), len(c.ids))
}

func readCorpus(conn *sql.DB) (*corpus, error) {
	rows, err := conn.Query(`SELECT e.chunk_id, e.embedding FROM chunk_embeddings e
		JOIN embedding_runs r ON r.id = e.embedding_run_id WHERE r.model = 'all-minilm' ORDER BY e.chunk_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := &corpus{dim: 384}
	for rows.Next() {
		var id int64
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		v := make([]float32, c.dim)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
		}
		v = normalise(v)
		c.ids = append(c.ids, id)
		c.f32 = append(c.f32, v...)
		var maxAbs float32
		for _, x := range v {
			if a := float32(math.Abs(float64(x))); a > maxAbs {
				maxAbs = a
			}
		}
		scale := maxAbs / 127
		c.scl = append(c.scl, scale)
		for _, x := range v {
			c.i8 = append(c.i8, int8(math.Round(float64(x/scale))))
		}
	}
	return c, rows.Err()
}

// topK scores every vector against q by cosine (both normalised, so a dot product) and returns the
// indices of the k best, best first. int8 switches to the quantised rows.
func topK(c *corpus, q []float32, k int, i8 bool) []int {
	type sc struct {
		i int
		s float32
	}
	best := make([]sc, 0, k+1)
	for r := range c.ids {
		var s float32
		if i8 {
			row := c.i8[r*c.dim : (r+1)*c.dim]
			for j, x := range row {
				s += q[j] * float32(x)
			}
			s *= c.scl[r]
		} else {
			row := c.f32[r*c.dim : (r+1)*c.dim]
			for j, x := range row {
				s += q[j] * x
			}
		}
		if len(best) < k || s > best[len(best)-1].s {
			best = append(best, sc{r, s})
			sort.Slice(best, func(a, b int) bool { return best[a].s > best[b].s })
			if len(best) > k {
				best = best[:k]
			}
		}
	}
	out := make([]int, len(best))
	for i, b := range best {
		out[i] = b.i
	}
	return out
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

func overlap(a, b []int) float64 {
	set := map[int]bool{}
	for _, x := range a {
		set[x] = true
	}
	n := 0
	for _, x := range b {
		if set[x] {
			n++
		}
	}
	return float64(n) / float64(len(a))
}

// hit is 1 when the source chunk is among the top results.
func hit(c *corpus, top []int, id int64) float64 {
	for _, r := range top {
		if c.ids[r] == id {
			return 1
		}
	}
	return 0
}

func load(path string) (*engine.Encoder, error) {
	g, err := engine.ReadGGUF(path)
	if err != nil {
		return nil, err
	}
	return engine.NewEncoder(g)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
