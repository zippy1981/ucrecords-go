// Command qlat measures the pure-Go encoder's latency on short queries, the cost that matters for
// interactive search. Single-query and concurrent timings are printed.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/zippy1981/ucrecords-go/experiments/embedding/engine"
)

var queries = []string{
	"bike lanes on Walnut Street",
	"which council members spoke on the bike lane",
	"backyard chickens ordinance residential",
	"zoning board variance for a fence",
	"budget hearing school tax levy 2026",
	"parking on Main Street near the train station",
}

func main() {
	gguf := flag.String("gguf", "", "all-minilm GGUF file")
	n := flag.Int("n", 60, "queries")
	c := flag.Int("c", 1, "concurrent workers")
	flag.Parse()
	g, err := engine.ReadGGUF(*gguf)
	if err != nil {
		fail(err)
	}
	enc, err := engine.NewEncoder(g)
	if err != nil {
		fail(err)
	}
	var mu sync.Mutex
	var lat []time.Duration
	jobs := make(chan int)
	var wg sync.WaitGroup
	start := time.Now()
	for w := 0; w < *c; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				t := time.Now()
				enc.Embed(queries[i%len(queries)])
				d := time.Since(t)
				mu.Lock()
				lat = append(lat, d)
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < *n; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(start)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p := func(f float64) time.Duration { return lat[int(f*float64(len(lat)-1))] }
	fmt.Printf("c=%d n=%d qps=%.1f p50=%s p95=%s\n", *c, *n, float64(*n)/elapsed.Seconds(), p(0.5), p(0.95))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
