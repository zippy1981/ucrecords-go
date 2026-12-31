// Command idxbench runs the ask/search query matrix (keyword, vector, hybrid, with and without the
// filter flags) through internal/search, the code path behind ask and search, and prints latency
// per filter class. Vector and hybrid use a fixed random query vector, so no Ollama server is
// needed: the cost of the database side is what the indexes change.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

var keywords = []string{
	"bike lane", "zoning ordinance", "budget hearing", "parking permit",
	"fence height", "school board", "sewer repair", "council vote",
}

type filterCase struct {
	name string
	f    search.Filters
}

var filters = []filterCase{
	{"none", search.Filters{}},
	{"gov", search.Filters{Governments: []string{"cranford"}}},
	{"kind", search.Filters{Kinds: []string{"minutes"}}},
	{"since", search.Filters{Since: "2025-01-01"}},
	{"gov+kind+since", search.Filters{Governments: []string{"cranford"}, Kinds: []string{"minutes"}, Since: "2025-01-01"}},
}

func main() {
	db := flag.String("db", "", "database file (a copy; the benchmark does not write)")
	label := flag.String("label", "config", "name of this index configuration")
	vecRuns := flag.Int("vec", 3, "vector and hybrid queries per filter case")
	plan := flag.Bool("plan", false, "print the query plan of one keyword query per filter case")
	flag.Parse()

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()

	if *plan {
		printPlans(conn)
		return
	}
	rng := rand.New(rand.NewSource(7))
	qv := unitVector(rng, 384)

	fmt.Printf("== %s\n", *label)
	for _, fc := range filters {
		var kw, vec, hyb []time.Duration
		for _, k := range keywords {
			kw = append(kw, timeIt(func() error {
				// The default model picks the chunk set, as ask does (nomic-1200 by default).
				_, err := search.Passages(conn, k, search.Options{Mode: search.ModeKeyword, Model: "nomic-embed-text:v1.5", Filters: fc.f, Limit: 5})
				return err
			}))
		}
		for i := 0; i < *vecRuns; i++ {
			vec = append(vec, timeIt(func() error {
				_, err := search.Passages(conn, keywords[i], search.Options{Mode: search.ModeVector,
					QueryVec: qv, Model: "all-minilm", Filters: fc.f, Limit: 5})
				return err
			}))
			hyb = append(hyb, timeIt(func() error {
				_, err := search.Passages(conn, keywords[i], search.Options{Mode: search.ModeHybrid,
					QueryVec: qv, Model: "all-minilm", Filters: fc.f, Limit: 5})
				return err
			}))
		}
		fmt.Printf("%-15s keyword p50=%-9s p95=%-9s | vector p50=%-9s | hybrid p50=%s\n",
			fc.name, pct(kw, .5), pct(kw, .95), pct(vec, .5), pct(hyb, .5))
	}
}

func printPlans(conn *sql.DB) {
	for _, fc := range filters {
		where, params := clauseFor(fc.f)
		q := `EXPLAIN QUERY PLAN SELECT c.id FROM chunks_fts JOIN chunks c ON c.id = chunks_fts.rowid
			JOIN document_info d ON d.id = c.document_id WHERE chunks_fts MATCH ? AND ` + where +
			` ORDER BY bm25(chunks_fts) LIMIT 50`
		args := append([]any{search.FTSQuery("bike lane")}, params...)
		rows, err := conn.Query(q, args...)
		if err != nil {
			fail(err)
		}
		fmt.Printf("-- %s\n", fc.name)
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				fail(err)
			}
			fmt.Println("   " + detail)
		}
		rows.Close()
	}
}

func timeIt(f func() error) time.Duration {
	start := time.Now()
	if err := f(); err != nil {
		fail(err)
	}
	return time.Since(start)
}

func pct(d []time.Duration, p float64) string {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(p*float64(len(s)-1))].Round(time.Millisecond).String()
}

func unitVector(rng *rand.Rand, dim int) []float64 {
	v := make([]float64, dim)
	var n float64
	for i := range v {
		v[i] = rng.NormFloat64()
		n += v[i] * v[i]
	}
	for i := range v {
		v[i] /= math.Sqrt(n)
	}
	return v
}

// clauseFor mirrors internal/search's filter clause (unexported there) for the plan printout.
func clauseFor(f search.Filters) (string, []any) {
	var parts []string
	var params []any
	if len(f.Governments) > 0 {
		parts = append(parts, "d.government_id IN (?)")
		params = append(params, f.Governments[0])
	}
	if len(f.Kinds) > 0 {
		parts = append(parts, "d.kind IN (?)")
		params = append(params, f.Kinds[0])
	}
	if f.Since != "" {
		parts = append(parts, "d.meeting_date >= ?")
		params = append(params, f.Since)
	}
	if len(parts) == 0 {
		return "1 = 1", params
	}
	return strings.Join(parts, " AND "), params
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
