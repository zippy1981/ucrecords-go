// Command kwload is a concurrent load test of keyword passage search (the code path behind the web
// server's keyword search). It reports errors, latency percentiles and peak heap.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

func main() {
	db := flag.String("db", "", "database file (read-only)")
	workers := flag.Int("c", 8, "concurrent queries")
	total := flag.Int("n", 200, "total queries")
	terms := flag.Int("terms", 6, "words per query")
	flag.Parse()

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(*workers)

	vocab := strings.Fields("council board township meeting ordinance zoning public motion parking street residential fence minutes agenda resolution budget school road park water sewer permit the and of")
	var errs, peak atomic.Int64
	var mu sync.Mutex
	var lat []time.Duration
	var errMsg string

	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				var q []string
				for k := 0; k < *terms; k++ {
					q = append(q, vocab[(i*7+k*3)%len(vocab)])
				}
				start := time.Now()
				_, err := search.Passages(conn, strings.Join(q, " "), search.Options{Mode: search.ModeKeyword, Limit: 5})
				d := time.Since(start)
				mu.Lock()
				lat = append(lat, d)
				mu.Unlock()
				if err != nil {
					errs.Add(1)
					mu.Lock()
					if errMsg == "" {
						errMsg = err.Error()
					}
					mu.Unlock()
				}
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				for {
					p := peak.Load()
					if int64(ms.HeapInuse) <= p || peak.CompareAndSwap(p, int64(ms.HeapInuse)) {
						break
					}
				}
			}
		}()
	}
	start := time.Now()
	for i := 0; i < *total; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(start)

	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p := func(f float64) time.Duration { return lat[int(f*float64(len(lat)-1))] }
	fmt.Printf("c=%d terms=%d n=%d errors=%d qps=%.1f p50=%s p95=%s p99=%s peak_heap_MB=%d\n",
		*workers, *terms, *total, errs.Load(), float64(*total)/elapsed.Seconds(),
		p(0.5), p(0.95), p(0.99), peak.Load()>>20)
	if errMsg != "" {
		fmt.Println("first error:", errMsg)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
