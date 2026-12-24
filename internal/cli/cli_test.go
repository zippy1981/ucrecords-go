package cli

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"

	_ "modernc.org/sqlite"
)

// run executes the CLI and returns its exit code, stdout and stderr.
func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := Run(args, &out, &errw)
	return code, out.String(), errw.String()
}

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(raw)
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		nil,
		{"bogus"},
		{"search"},                  // no query
		{"search", "a", "b"},        // two queries
		{"ask", "q", "-m", "fuzzy"}, // unknown mode
		{"ask", "q", "-f", "xml"},   // unknown format
		{"report"},                  // no report named
		{"report", "weekly"},        // unknown report
		{"report", "meetings", "-format", "xml"},
		{"search", "q", "--nosuchflag"},
	}
	for _, args := range cases {
		if code, _, _ := run(t, args...); code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, code)
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	if code, out, _ := run(t, "help"); code != 0 || !strings.Contains(out, "ucr search") {
		t.Errorf("help: exit %d, output %q", code, out)
	}
	if code, out, _ := run(t, "version"); code != 0 || !strings.HasPrefix(out, "ucr ") {
		t.Errorf("version: exit %d, output %q", code, out)
	}
}

func TestSearchFlagsWorkAfterTheQuery(t *testing.T) {
	db := storetest.New(t)
	code, out, errw := run(t, "search", "bike", "--db", db, "-g", "example-city", "-m", "keyword")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(out, "Government : example-city") || strings.Contains(out, "example-town") {
		t.Errorf("government filter not applied:\n%s", out)
	}
	if !strings.Contains(out, "https://example.org/agenda-0401.pdf") {
		t.Errorf("no citation:\n%s", out)
	}
}

func TestSearchAndAskGiveTheSameOutput(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t, storetest.Model)
	args := []string{"--db", db, "--ollama-url", srv.URL, "--model", storetest.Model, "-f", "json"}
	_, askOut, _ := run(t, append([]string{"ask", "bike lane"}, args...)...)
	_, searchOut, _ := run(t, append([]string{"search", "bike lane"}, args...)...)
	if askOut != searchOut {
		t.Errorf("search and ask differ:\nask:\n%s\nsearch:\n%s", askOut, searchOut)
	}
}

func TestKindAndDateFlags(t *testing.T) {
	db := storetest.New(t)
	code, out, _ := run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "-k", "agenda", "-f", "json")
	var recs []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &recs) != nil || len(recs) != 1 || recs[0]["kind"] != "agenda" {
		t.Errorf("-k agenda: exit %d\n%s", code, out)
	}
	code, out, _ = run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "--since", "2026-03-01", "--until", "2026-03-31", "-f", "json")
	if code != 0 || json.Unmarshal([]byte(out), &recs) != nil || len(recs) != 1 || recs[0]["kind"] != "minutes" {
		t.Errorf("--since/--until: exit %d\n%s", code, out)
	}
}

func TestBadFilterValuesAreUsageErrors(t *testing.T) {
	db := storetest.New(t)
	for _, args := range [][]string{
		{"ask", "q", "--db", db, "-k", "budget"},
		{"ask", "q", "--db", db, "--since", "01/03/2026"},
		{"search", "q", "--db", db, "--until", "soon"},
	} {
		if code, _, errw := run(t, args...); code != 2 || errw == "" {
			t.Errorf("%v: exit %d, stderr %q; want usage error 2", args, code, errw)
		}
	}
}

func TestAskKeywordListAndJSON(t *testing.T) {
	db := storetest.New(t)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "-m", "keyword")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(out, "Government : ") || !strings.Contains(out, "Match      : keyword") {
		t.Errorf("list output:\n%s", out)
	}

	code, out, _ = run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "-f", "json")
	if code != 0 {
		t.Fatalf("json exit %d", code)
	}
	var recs []map[string]any
	if err := json.Unmarshal([]byte(out), &recs); err != nil || len(recs) != 2 {
		t.Fatalf("json: %v, %d records\n%s", err, len(recs), out)
	}
}

func TestAskHybridUsesOllama(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t, storetest.Model)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "--ollama-url", srv.URL, "--model", storetest.Model, "-f", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(out, `"match": "keyword+vector"`) {
		t.Errorf("hybrid did not fuse both rankings:\n%s", out)
	}
}

func TestAskVectorNeedsOllama(t *testing.T) {
	db := storetest.New(t)
	code, _, errw := run(t, "ask", "bike lane", "--db", db, "-m", "vector",
		"--ollama-url", "http://127.0.0.1:1")
	if code != 1 || !strings.Contains(errw, "ollama") {
		t.Errorf("exit %d, stderr %q; want 1 with an Ollama error", code, errw)
	}
}

func TestMissingDatabaseIsAnErrorAndNotCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.sqlite")
	for _, args := range [][]string{
		{"search", "x", "--db", path},
		{"ask", "x", "--db", path, "-m", "keyword"},
		{"report", "meetings", "--db", path},
	} {
		code, _, errw := run(t, args...)
		if code != 1 || !strings.Contains(errw, "no database") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errw)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a command created the database file")
	}
}

func TestReportExplainsOldDatabase(t *testing.T) {
	// A database from before the integer-key schema: no document_info view.
	path := filepath.Join(t.TempDir(), "old.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE documents (sha256 TEXT PRIMARY KEY, government_id TEXT)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	code, _, errw := run(t, "report", "meetings", "--db", path)
	if code != 1 || !strings.Contains(errw, "older schema") {
		t.Errorf("exit %d, stderr %q; want a plain message about the older schema", code, errw)
	}
}

func TestReportOutputs(t *testing.T) {
	db := storetest.New(t)

	code, out, _ := run(t, "report", "meetings", "--db", db, "--format", "table")
	if code != 0 || !strings.Contains(out, "government_id") {
		t.Errorf("table: exit %d\n%s", code, out)
	}

	code, out, _ = run(t, "report", "meetings", "--db", db, "--summary", "--format", "markdown")
	if code != 0 || !strings.Contains(out, "# Meeting summary") {
		t.Errorf("summary markdown: exit %d\n%s", code, out)
	}

	code, out, _ = run(t, "report", "meetings", "--db", db, "--summary", "--format", "json")
	var items []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &items) != nil || len(items) != 2 {
		t.Errorf("summary json: exit %d\n%s", code, out)
	}

	dest := filepath.Join(t.TempDir(), "meetings.csv")
	code, out, _ = run(t, "report", "meetings", "--db", db, "--format", "csv", "-o", dest)
	if code != 0 || !strings.Contains(out, "wrote 3 row(s)") {
		t.Errorf("csv -o: exit %d\n%s", code, out)
	}
	raw, err := os.ReadFile(dest)
	if err != nil || !strings.HasPrefix(string(raw), "government_id,") {
		t.Errorf("csv file not written: %v", err)
	}
}

func TestGovernmentsCommand(t *testing.T) {
	db := storetest.New(t)
	code, out, _ := run(t, "governments", "--db", db)
	if code != 0 || !strings.Contains(out, "3 governments, 2 working") {
		t.Errorf("table: exit %d\n%s", code, out)
	}
	code, out, _ = run(t, "governments", "--db", db, "--working", "--json")
	var recs []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &recs) != nil || len(recs) != 2 {
		t.Errorf("working json: exit %d\n%s", code, out)
	}
	code, _, errw := run(t, "governments", "--db", filepath.Join(t.TempDir(), "none.sqlite"))
	if code != 1 || errw == "" {
		t.Errorf("missing database: exit %d, stderr %q", code, errw)
	}
}

// The governments come from the database alone, so the command takes no path to a registry file.
func TestGovernmentsTakesNoRegistryFile(t *testing.T) {
	if code, _, _ := run(t, "governments", "--path", "registry.file"); code != 2 {
		t.Errorf("a registry file flag: exit %d, want 2 (usage)", code)
	}
}

// Every command is read-only: the database file is byte-for-byte the same afterwards.
func TestCommandsNeverWriteTheDatabase(t *testing.T) {
	db := storetest.New(t)
	srv := ollamaWith(t, storetest.Model)
	before := fileDigest(t, db)

	runs := [][]string{
		{"search", "bike", "--db", db, "-m", "keyword"},
		{"ask", "bike lane", "--db", db, "-m", "keyword"},
		{"ask", "bike lane", "--db", db, "--ollama-url", srv.URL},
		{"report", "meetings", "--db", db, "--summary"},
		{"report", "meetings", "--db", db, "--missing", "--format", "markdown"},
		{"governments", "--db", db, "--json"},
	}
	for _, args := range runs {
		if code, _, errw := run(t, args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errw)
		}
	}
	if fileDigest(t, db) != before {
		t.Fatal("a read-only command changed the database file")
	}
}

func TestGovernmentFlagIgnoresCaseAndAccents(t *testing.T) {
	db := storetest.New(t)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "-g", "EXAMPLE-CITY", "-f", "json")
	var recs []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &recs) != nil || len(recs) != 1 || recs[0]["government"] != "example-city" {
		t.Errorf("ask -g EXAMPLE-CITY: exit %d, stderr %q\n%s", code, errw, out)
	}
	code, out, errw = run(t, "report", "meetings", "--db", db, "-g", "Township of EXAMPLE", "--format", "json")
	if code != 0 || !strings.Contains(out, "example-town") || strings.Contains(out, "example-city") {
		t.Errorf("report -g: exit %d, stderr %q\n%s", code, errw, out)
	}
	if code, _, errw := run(t, "report", "meetings", "--db", db, "-g", "nowhere"); code != 1 || !strings.Contains(errw, "no government matches") {
		t.Errorf("unknown government: exit %d, stderr %q", code, errw)
	}
}

func TestGovernmentFlagTakesAList(t *testing.T) {
	db := storetest.New(t)
	code, out, errw := run(t, "ask", "bike lane", "--db", db, "-m", "keyword", "-g", "example-town,example-city", "-f", "json")
	var recs []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &recs) != nil || len(recs) != 2 {
		t.Errorf("ask -g a,b: exit %d, stderr %q\n%s", code, errw, out)
	}
	code, out, errw = run(t, "report", "meetings", "--db", db, "-g", "example-town,example-city", "--format", "json")
	if code != 0 || !strings.Contains(out, "example-town") || !strings.Contains(out, "example-city") {
		t.Errorf("report -g a,b: exit %d, stderr %q", code, errw)
	}
	if code, _, _ := run(t, "report", "meetings", "--db", db, "-g", "example-town,"); code != 1 {
		t.Errorf("a trailing comma: exit %d, want 1", code)
	}
}

func TestSearchIsOverWholeDocumentsByDefault(t *testing.T) {
	db := storetest.New(t)
	// The budget agenda has a page and no chunks: only whole-document search finds it.
	code, out, errw := run(t, "search", "budget", "--db", db, "-m", "keyword", "-f", "json")
	if code != 0 || !strings.Contains(out, "agenda-0202.pdf") {
		t.Fatalf("default search: exit %d, stderr %q\n%s", code, errw, out)
	}
	code, out, _ = run(t, "search", "budget", "--db", db, "-m", "keyword", "-f", "json", "--whole-document=false")
	if code != 0 || strings.Contains(out, "agenda-0202.pdf") {
		t.Errorf("--whole-document=false still searched pages: exit %d\n%s", code, out)
	}
}

func TestTheWholeDocumentSettingTurnsItOff(t *testing.T) {
	db := storetest.New(t)
	t.Setenv("UCR_SEARCH_WHOLE_DOCUMENT", "0")
	code, out, _ := run(t, "ask", "budget", "--db", db, "-m", "keyword", "-f", "json")
	if code != 0 || strings.Contains(out, "agenda-0202.pdf") {
		t.Errorf("UCR_SEARCH_WHOLE_DOCUMENT=0 still searched pages: exit %d\n%s", code, out)
	}
	code, out, _ = run(t, "ask", "budget", "--db", db, "-m", "keyword", "-f", "json", "--whole-document")
	if code != 0 || !strings.Contains(out, "agenda-0202.pdf") {
		t.Errorf("--whole-document did not override the setting: exit %d\n%s", code, out)
	}
}

// `ucr report meetings --format json`: a field missing in the database is null, never "".
func TestReportJSONWritesNullForMissingValues(t *testing.T) {
	code, out, errw := run(t, "report", "meetings", "--format", "json", "--db", storetest.New(t))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	byURL := map[string]map[string]any{}
	for _, r := range rows {
		byURL[r["source_url"].(string)] = r
	}
	cases := []struct {
		url, field string
		want       any
	}{
		{"https://example.org/agenda-0401.pdf", "posted_at", nil},
		{"https://example.org/agenda-0401.pdf", "posted_minus_meeting_days", nil},
		{"https://example.org/agenda-0401.pdf", "meeting_type", "Official"},
		{"https://example.org/agenda-0202.pdf", "meeting_id", nil},
		{"https://example.org/agenda-0202.pdf", "meeting_type", nil},
		{"https://example.org/agenda-0202.pdf", "posted_minus_meeting_days", float64(-3)},
		{"https://example.org/minutes-0302.pdf", "meeting_id", "example-town:township-committee:2026-03-02"},
	}
	for _, c := range cases {
		got, present := byURL[c.url][c.field]
		if !present || got != c.want {
			t.Errorf("%s %s = %#v (present %v), want %#v", c.url, c.field, got, present, c.want)
		}
	}
	if strings.Contains(out, `": ""`) {
		t.Errorf("an empty string was written:\n%s", out)
	}
}

// The CSV keeps an empty cell for a missing value: null is a JSON form only.
func TestReportCSVLeavesMissingValuesEmpty(t *testing.T) {
	code, out, errw := run(t, "report", "meetings", "--format", "csv", "-g", "example-city", "--db", storetest.New(t))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || lines[1] != "example-city,agenda,2026-04-01,,,Official,Agenda April 1,example-city:city-council:2026-04-01,https://example.org/agenda-0401.pdf" {
		t.Errorf("csv = %q", lines)
	}
}
