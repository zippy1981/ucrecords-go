// Command vecpath times the current vector search path (internal/search, mode vector) over the
// stored all-minilm vectors. It uses a fixed random query, so no model or server is needed; only the
// latency of the scan matters here.
package main

import (
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

func main() {
	db := flag.String("db", "", "database file (read-only)")
	n := flag.Int("n", 5, "queries")
	flag.Parse()
	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	rng := rand.New(rand.NewSource(1))
	var lat []time.Duration
	for i := 0; i < *n; i++ {
		q := make([]float64, 384)
		var norm float64
		for j := range q {
			q[j] = rng.NormFloat64()
			norm += q[j] * q[j]
		}
		for j := range q {
			q[j] /= math.Sqrt(norm)
		}
		start := time.Now()
		_, err := search.Passages(conn, "bike lane", search.Options{Mode: search.ModeVector,
			QueryVec: q, Model: "all-minilm", Limit: 5})
		lat = append(lat, time.Since(start))
		if err != nil {
			fail(err)
		}
	}
	sort.Slice(lat, func(a, b int) bool { return lat[a] < lat[b] })
	fmt.Printf("vector path (SQLite scan per query): n=%d p50=%s max=%s\n", *n, lat[len(lat)/2], lat[len(lat)-1])
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
