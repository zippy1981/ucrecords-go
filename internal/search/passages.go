// Package search ranks passages of the published database: keyword (BM25 over whole pages, or
// over chunks), vector (cosine over the stored embeddings) and hybrid (reciprocal rank fusion of
// the two). It is the only search over the database; union-county-records builds the database
// and does not rank it.
//
// Every hit carries its provenance: government, source URL, page range, source sha256 and
// character offsets. Nothing here writes to the database.
package search

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Modes a passage search can run in.
const (
	ModeKeyword = "keyword"
	ModeVector  = "vector"
	ModeHybrid  = "hybrid"
)

const (
	rrfK       = 60 // reciprocal rank fusion constant
	candidates = 50 // how many ranked candidates each mode contributes before fusion
)

// Passage is one ranked chunk with its document's provenance.
type Passage struct {
	ChunkID     int64
	Government  string
	Body        string
	Kind        string
	MeetingDate sql.NullString
	SourceURL   string
	Ext         string
	SHA256      string
	PageStart   int
	PageEnd     int
	CharStart   int
	CharEnd     int
	Text        string
	Score       float64
	MatchedBy   string // "keyword", "vector" or "keyword+vector"
}

// Citation is the source link with its page range, content address and character span.
func (p Passage) Citation() string {
	anchor := ""
	if p.Ext == "pdf" {
		anchor = fmt.Sprintf("#page=%d", p.PageStart)
	}
	pages := fmt.Sprintf("p.%d", p.PageStart)
	if p.PageStart != p.PageEnd {
		pages = fmt.Sprintf("pp.%d-%d", p.PageStart, p.PageEnd)
	}
	return fmt.Sprintf("%s%s (%s, sha256:%s, chars %d-%d)",
		p.SourceURL, anchor, pages, prefix(p.SHA256, 12), p.CharStart, p.CharEnd)
}

// Options controls one passage search.
type Options struct {
	Mode     string    // ModeKeyword (default), ModeVector or ModeHybrid
	QueryVec []float64 // required for vector and hybrid
	Model    string    // embedding model whose vectors to compare with; required for vector and hybrid
	Filters  Filters   // narrow the candidates before ranking
	Limit    int       // passages to return
	// WholeDocument makes keyword search rank pages (pages_fts: every page's full text) instead
	// of the chunks of one chunk set. A document is found wherever its text matches, even with
	// no chunks, and the passage is its best page. Vector and hybrid search still rank chunks,
	// because the vectors belong to chunks. See WholeDocumentFromEnv.
	WholeDocument bool
}

// WholeDocumentEnv is the setting that turns whole-document keyword search off ("0", "false",
// "no" or "off"). Unset or any other value leaves it on.
const WholeDocumentEnv = "UCR_SEARCH_WHOLE_DOCUMENT"

// pageSeparator joins a document's pages into its text, as the pipeline does (PAGE_SEPARATOR in
// union-county-records). Page offsets are offsets in that text, like chunk offsets.
const pageSeparator = "\n\n"

// WholeDocumentFromEnv reads WholeDocumentEnv with getenv. The default is on.
func WholeDocumentFromEnv(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(WholeDocumentEnv))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

// wordPattern matches the runs of letters, digits and underscores that count as words.
// Python's \w is Unicode-aware, so letters and digits are spelled out here.
var wordPattern = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// FTSQuery quotes each word so punctuation in user input cannot break FTS5 syntax. Words are
// joined with OR.
func FTSQuery(text string) string {
	words := wordPattern.FindAllString(text, -1)
	if len(words) == 0 {
		return `""`
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = `"` + w + `"`
	}
	return strings.Join(quoted, " OR ")
}

// Passages runs a passage search over an opened database: over chunks, or over whole pages for
// keyword search with Options.WholeDocument.
func Passages(db *sql.DB, query string, opts Options) ([]Passage, error) {
	mode := opts.Mode
	if mode == "" {
		mode = ModeKeyword
	}
	if mode != ModeKeyword && mode != ModeVector && mode != ModeHybrid {
		return nil, fmt.Errorf("unknown mode %q", mode)
	}
	if mode != ModeKeyword && (len(opts.QueryVec) == 0 || opts.Model == "") {
		return nil, fmt.Errorf("%s search needs a query vector and a model", mode)
	}

	if mode == ModeKeyword && opts.WholeDocument {
		return pagePassages(db, query, opts)
	}

	rankings := map[string][]int64{}
	var order []string // rankings in a fixed order, so ties resolve the same way every run
	// Keyword search reads only the chunk set of the run it is asked for (the model's run). With no
	// model, the first run's set. A database with no run is searched in full.
	setID, hasSet, err := chunkSetFor(db, opts.Model)
	if err != nil {
		return nil, err
	}
	if mode == ModeKeyword || mode == ModeHybrid {
		ids, err := keywordRanking(db, query, opts.Filters, setID, hasSet)
		if err != nil {
			return nil, err
		}
		rankings[ModeKeyword] = ids
		order = append(order, ModeKeyword)
	}
	if mode == ModeVector || mode == ModeHybrid {
		ids, err := vectorRanking(db, opts.QueryVec, opts.Model, opts.Filters)
		if err != nil {
			return nil, err
		}
		rankings[ModeVector] = ids
		order = append(order, ModeVector)
	}

	scores, matched, ids := fuse(rankings, order)
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}

	var out []Passage
	seenDocs := map[string]bool{}
	for _, id := range ids {
		p, err := loadPassage(db, id)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		// One passage per source document: the best-ranked chunk wins, so a minutes file that
		// matches in many chunks does not fill the limit on its own.
		if seenDocs[p.SHA256] {
			continue
		}
		seenDocs[p.SHA256] = true
		p.Score = scores[id]
		p.MatchedBy = matched[id]
		out = append(out, *p)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// chunkSetFor returns the chunk set of the model's run, or of the first run when model is empty.
// ok is false when there is no such run, in which case the caller does not filter by set.
func chunkSetFor(db *sql.DB, model string) (id int64, ok bool, err error) {
	var row *sql.Row
	if model != "" {
		row = db.QueryRow(`SELECT chunk_set_id FROM embedding_runs WHERE model = ?`, model)
	} else {
		row = db.QueryRow(`SELECT chunk_set_id FROM embedding_runs ORDER BY id LIMIT 1`)
	}
	switch err := row.Scan(&id); {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("embedding run: %w", err)
	}
	return id, true, nil
}

func keywordRanking(db *sql.DB, query string, f Filters, setID int64, hasSet bool) ([]int64, error) {
	where, params := f.clause()
	args := append([]any{FTSQuery(query)}, params...)
	setClause := ""
	if hasSet {
		setClause = " AND c.chunk_set_id = ?"
		args = append(args, setID)
	}
	args = append(args, candidates)
	rows, err := db.Query(
		`SELECT c.id FROM chunks_fts
		 JOIN chunks c ON c.id = chunks_fts.rowid
		 JOIN document_info d ON d.id = c.document_id
		 WHERE chunks_fts MATCH ? AND `+where+setClause+`
		 ORDER BY bm25(chunks_fts) LIMIT ?`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("keyword search: %w", err)
	}
	defer rows.Close()
	return scanIDs(rows)
}

// scored is a chunk and its cosine similarity with the query.
type scored struct {
	id    int64
	score float64
}

// vectorRanking scores every stored vector for the model by cosine similarity with the query, and
// returns the best candidates. It reads the run's sqlite-vec storage when the build has it in a
// layout ucr knows (see vec0.go), and chunk_embeddings otherwise. Both give the same ranking.
func vectorRanking(db *sql.DB, query []float64, model string, f Filters) ([]int64, error) {
	all, err := vectorScores(db, query, model, f)
	if err != nil {
		return nil, err
	}
	return topIDs(all), nil
}

// topIDs sorts the scores best first and returns the ids of the best candidates.
func topIDs(all []scored) []int64 {
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].id > all[j].id // ties: larger id first, as the Python tuple sort does
	})
	if len(all) > candidates {
		all = all[:candidates]
	}
	ids := make([]int64, len(all))
	for i, s := range all {
		ids[i] = s.id
	}
	return ids
}

// vectorSource says where vectorScores reads the model's vectors: "vec0" (the run's sqlite-vec
// storage) or "chunk_embeddings", and for vec0 the run's id and dimensions. A model with more than
// one run is read from chunk_embeddings, which scans every run of the model.
func vectorSource(db *sql.DB, model string) (source string, runID, dims int64, err error) {
	rows, err := db.Query(`SELECT id, dimensions FROM embedding_runs WHERE model = ?`, model)
	if err != nil {
		return "", 0, 0, fmt.Errorf("vector search: %w", err)
	}
	runs := 0
	for rows.Next() {
		if err := rows.Scan(&runID, &dims); err != nil {
			rows.Close()
			return "", 0, 0, err
		}
		runs++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", 0, 0, err
	}
	if runs != 1 {
		return "chunk_embeddings", 0, 0, nil
	}
	ok, err := vec0Usable(db, runID)
	if err != nil {
		return "", 0, 0, err
	}
	if !ok {
		return "chunk_embeddings", 0, 0, nil
	}
	return "vec0", runID, dims, nil
}

func vectorScores(db *sql.DB, query []float64, model string, f Filters) ([]scored, error) {
	source, runID, dims, err := vectorSource(db, model)
	if err != nil {
		return nil, err
	}
	// A filtered search reads only the matching documents' rows of chunk_embeddings, through its
	// indexes, which is faster than reading every block of the sqlite-vec storage.
	if source != "vec0" || f.Active() {
		return embeddingScores(db, query, model, f)
	}
	if int(dims) != len(query) {
		return nil, fmt.Errorf("query has %d dimensions, stored vectors have %d", len(query), dims)
	}
	return vec0Scores(db, runID, query)
}

// embeddingScores scans chunk_embeddings, one row per chunk.
func embeddingScores(db *sql.DB, query []float64, model string, f Filters) ([]scored, error) {
	where, params := f.clause()
	args := append([]any{model}, params...)
	rows, err := db.Query(
		`SELECT e.chunk_id, e.embedding FROM chunk_embeddings e
		 JOIN embedding_runs r ON r.id = e.embedding_run_id
		 JOIN chunks c ON c.id = e.chunk_id
		 JOIN document_info d ON d.id = c.document_id
		 WHERE r.model = ? AND `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer rows.Close()

	var all []scored
	for rows.Next() {
		var id int64
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			return nil, err
		}
		vec, err := fromBlob(blob)
		if err != nil {
			return nil, fmt.Errorf("chunk %d: %w", id, err)
		}
		if len(vec) != len(query) {
			return nil, fmt.Errorf("query has %d dimensions, stored vectors have %d", len(query), len(vec))
		}
		all = append(all, scored{id, cosine(query, vec)})
	}
	return all, rows.Err()
}

// fuse combines rankings with reciprocal rank fusion. It returns each chunk's fused score, the
// rankings it appeared in, and the chunk ids sorted best first.
func fuse(rankings map[string][]int64, order []string) (map[int64]float64, map[int64]string, []int64) {
	scores := map[int64]float64{}
	matched := map[int64]string{}
	var first []int64
	for _, name := range order {
		for rank, id := range rankings[name] {
			if _, seen := scores[id]; !seen {
				first = append(first, id)
			}
			scores[id] += 1.0 / float64(rrfK+rank+1)
			if matched[id] == "" {
				matched[id] = name
			} else {
				matched[id] += "+" + name
			}
		}
	}
	sort.SliceStable(first, func(i, j int) bool { return scores[first[i]] > scores[first[j]] })
	return scores, matched, first
}

func loadPassage(db *sql.DB, chunkID int64) (*Passage, error) {
	var p Passage
	err := db.QueryRow(
		`SELECT d.government_id, d.body, d.kind, d.meeting_date, d.source_url, d.ext,
		        d.sha256, c.page_start, c.page_end, c.char_start, c.char_end, c.chunk_text
		 FROM chunks c JOIN document_info d ON d.id = c.document_id
		 WHERE c.id = ?`, chunkID,
	).Scan(&p.Government, &p.Body, &p.Kind, &p.MeetingDate, &p.SourceURL, &p.Ext,
		&p.SHA256, &p.PageStart, &p.PageEnd, &p.CharStart, &p.CharEnd, &p.Text)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.ChunkID = chunkID
	return &p, nil
}

// pagePassages is keyword search over whole pages: BM25 over pages_fts, one passage per source
// document (its best page), scored by rank as the chunk search is.
func pagePassages(db *sql.DB, query string, opts Options) ([]Passage, error) {
	where, params := opts.Filters.clause()
	args := append([]any{FTSQuery(query)}, params...)
	args = append(args, candidates)
	rows, err := db.Query(
		`SELECT p.id FROM pages_fts
		 JOIN pages p ON p.id = pages_fts.rowid
		 JOIN document_info d ON d.id = p.document_id
		 WHERE pages_fts MATCH ? AND `+where+`
		 ORDER BY bm25(pages_fts) LIMIT ?`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("whole-document keyword search: %w", err)
	}
	ids, err := scanIDs(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	scores, matched, ordered := fuse(map[string][]int64{ModeKeyword: ids}, []string{ModeKeyword})
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	var out []Passage
	seenDocs := map[string]bool{}
	for _, id := range ordered {
		p, err := loadPagePassage(db, id)
		if err != nil {
			return nil, err
		}
		if p == nil || seenDocs[p.SHA256] {
			continue
		}
		seenDocs[p.SHA256] = true
		p.Score = scores[id]
		p.MatchedBy = matched[id]
		out = append(out, *p)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// loadPagePassage reads one page as a passage. Its offsets are the page's span in the document
// text: the pages before it, each followed by the page separator.
func loadPagePassage(db *sql.DB, pageID int64) (*Passage, error) {
	var p Passage
	var before int
	err := db.QueryRow(
		`SELECT d.government_id, d.body, d.kind, d.meeting_date, d.source_url, d.ext, d.sha256,
		        p.page_no, p.page_text,
		        (SELECT COALESCE(SUM(length(q.page_text)), 0) + COUNT(*) * ?
		           FROM pages q WHERE q.document_id = p.document_id AND q.page_no < p.page_no)
		 FROM pages p JOIN document_info d ON d.id = p.document_id
		 WHERE p.id = ?`, len(pageSeparator), pageID,
	).Scan(&p.Government, &p.Body, &p.Kind, &p.MeetingDate, &p.SourceURL, &p.Ext,
		&p.SHA256, &p.PageStart, &p.Text, &before)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("page %d: %w", pageID, err)
	}
	p.PageEnd = p.PageStart
	p.CharStart = before
	p.CharEnd = before + len([]rune(p.Text))
	return &p, nil
}

func scanIDs(rows *sql.Rows) ([]int64, error) {
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// fromBlob decodes little-endian float32 values, the layout the pipeline stores.
func fromBlob(blob []byte) ([]float64, error) {
	if len(blob)%4 != 0 {
		return nil, fmt.Errorf("embedding blob is %d bytes, not a multiple of 4", len(blob))
	}
	out := make([]float64, len(blob)/4)
	for i := range out {
		out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:])))
	}
	return out, nil
}

func cosine(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// prefix returns at most n bytes of s. Hashes are ASCII, so this never splits a character.
func prefix(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}
