// Command mkkeyq writes the lexical held-out query set: for each sampled chunk, four of its
// distinctive content words, in the order they first appear. The source document is the answer.
// No model is used, so this set does not measure meaning, only word matching. Output: JSON lines
// with ids and the query only.
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"strings"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

var (
	wordRE = regexp.MustCompile(`[A-Za-z]{5,}`)
	stop   = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields(`about above after again against along also among because before being below
		between could during each either every first found given however ihave include includes including into
		later meeting minutes motion moved onto other otherwise public regular resolution their there these
		those through under until upon very were what when where which while whose will with within without
		would should shall being town township council committee board borough city county present absent
		also the and that this from have been they them than then also date time item`) {
		stop[w] = true
	}
}

func main() {
	db := flag.String("db", "", "database file (read-only)")
	out := flag.String("out", "keyq.jsonl", "output JSON lines")
	n := flag.Int("n", 150, "queries per chunk set")
	seed := flag.Int64("seed", 20261206, "sampling seed")
	flag.Parse()

	conn, err := store.Open(*db)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	f, err := os.Create(*out)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	rng := rand.New(rand.NewSource(*seed))
	for _, set := range []struct {
		id   int
		name string
	}{{1, "minilm-256"}, {2, "nomic-1200"}} {
		rows, err := sample(conn, set.id, *n*3)
		if err != nil {
			fail(err)
		}
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		done := 0
		for _, r := range rows {
			if done == *n {
				break
			}
			words := keyWords(r.text, 4)
			if len(words) < 4 {
				continue
			}
			done++
			if err := enc.Encode(map[string]any{"chunk_set": set.name, "chunk_id": r.id, "doc": r.doc,
				"query": strings.Join(words, " ")}); err != nil {
				fail(err)
			}
		}
		fmt.Fprintf(os.Stderr, "%s: %d queries\n", set.name, done)
	}
}

// keyWords picks k distinct content words, the longest first, in order of appearance.
func keyWords(text string, k int) []string {
	seen := map[string]bool{}
	var cands []string
	for _, w := range wordRE.FindAllString(text, -1) {
		lw := strings.ToLower(w)
		if stop[lw] || seen[lw] {
			continue
		}
		seen[lw] = true
		cands = append(cands, lw)
	}
	// Prefer longer words: they are more specific.
	for len(cands) > k {
		short := 0
		for i, w := range cands {
			if len(w) < len(cands[short]) {
				short = i
			}
		}
		cands = append(cands[:short], cands[short+1:]...)
	}
	return cands
}

type sampled struct {
	id   int64
	doc  string
	text string
}

func sample(conn *sql.DB, set int, limit int) ([]sampled, error) {
	rows, err := conn.Query(`SELECT c.id, d.sha256, c.chunk_text FROM chunks c
		JOIN documents d ON d.id = c.document_id WHERE c.chunk_set_id = ?
		ORDER BY RANDOM() LIMIT ?`, set, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sampled
	for rows.Next() {
		var s sampled
		if err := rows.Scan(&s.id, &s.doc, &s.text); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
