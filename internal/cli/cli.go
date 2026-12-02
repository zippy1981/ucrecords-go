// Package cli implements the `ucr` command line. Every command here only reads: it opens the
// published database read-only, reads sources.yaml, and asks a local Ollama server to embed a
// question. None of them write to the database or to the data folder.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/zippy1981/ucrecords-go/internal/governments"
	"github.com/zippy1981/ucrecords-go/internal/jsonout"
	"github.com/zippy1981/ucrecords-go/internal/ollama"
	"github.com/zippy1981/ucrecords-go/internal/report"
	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

// Version is set at build time with -ldflags "-X .../internal/cli.Version=...".
var Version = "dev"

// Defaults match the pinned values in union-county-records config.toml. Override them with
// the environment variables or the flags.
const (
	dataDirName      = ".ucrecords"
	defaultOllamaURL = "http://127.0.0.1:11434"
	defaultModel     = "nomic-embed-text:v1.5"
	defaultSources   = "sources.yaml"
)

// dbDefaultHelp describes where the database is looked for by default, on each platform.
const dbDefaultHelp = `$HOME/.ucrecords/data/ucrecords.sqlite (on Windows: %USERPROFILE%\.ucrecords\data\ucrecords.sqlite)`

// defaultDBPath is the database file used when neither --db nor UCR_DB is set:
// <home>/.ucrecords/data/ucrecords.sqlite. On Windows the home is %USERPROFILE%.
func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		// No home directory (for example in a container with no HOME): use a relative folder.
		return filepath.Join(dataDirName, "data", "ucrecords.sqlite")
	}
	return filepath.Join(home, dataDirName, "data", "ucrecords.sqlite")
}

// usage returns the help text, with the platform-specific default database path filled in.
func usage() string {
	return fmt.Sprintf(usageTemplate, dbDefaultHelp)
}

const usageTemplate = `ucr: read-only search and reports over the published ucrecords database

Usage:
  ucr search <query> [-g ID] [-l N] [--db PATH]
  ucr ask <question> [-m keyword|vector|hybrid] [-g ID] [-l N] [-f list|table|json|csv]
                     [--text-chars N] [--db PATH] [--ollama-url URL] [--model NAME]
  ucr report meetings [-g ID] [--since DATE] [--until DATE] [--missing] [--summary]
                      [--format table|csv|json|markdown] [-o FILE] [--db PATH]
  ucr governments [--sources PATH] [--working] [--json]
  ucr version

Environment (flags override these):
  UCR_DB          database file. Default: %s
  UCR_OLLAMA_URL  Ollama server for vector search (default http://127.0.0.1:11434)
  UCR_MODEL       embedding model                 (default nomic-embed-text:v1.5)
  UCR_SOURCES     sources.yaml path               (default sources.yaml)

Exit codes: 0 success, 1 runtime error, 2 usage error.
`

// dbFlagHelp is the help text for --db.
var dbFlagHelp = "database file; env UCR_DB. Default: " + dbDefaultHelp

// Run executes one command and returns its exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage())
		return 2
	}
	var code int
	switch args[0] {
	case "search":
		code = runSearch(args[1:], stdout, stderr)
	case "ask":
		code = runAsk(args[1:], stdout, stderr)
	case "report":
		code = runReport(args[1:], stdout, stderr)
	case "governments":
		code = runGovernments(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "ucr", Version)
		code = 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage())
		code = 0
	default:
		fmt.Fprintf(stderr, "ucr: unknown command %q\n\n%s", args[0], usage())
		code = 2
	}
	return code
}

// newFlagSet returns a flag set that reports its own errors and usage on stderr.
func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("ucr "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parseArgs parses flags wherever they appear, so `ucr search "bike lane" -g cranford` works
// as it does with the Python tool. It returns the positional arguments.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// flagFailed maps a flag-parsing error to an exit code: -h is success, anything else is usage.
func flagFailed(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "error: %v\n", err)
	return 1
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// terminalWidth is the list format's line width: $COLUMNS if set, else 100.
func terminalWidth() int {
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return 100
}

func runSearch(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("search", stderr)
	dbPath := fs.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	var government string
	fs.StringVar(&government, "g", "", "only documents from this government id")
	fs.StringVar(&government, "government", "", "only documents from this government id")
	fs.StringVar(&government, "gov", "", "only documents from this government id")
	limit := fs.Int("l", 10, "number of pages to show")
	fs.IntVar(limit, "limit", 10, "number of pages to show")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return flagFailed(err)
	}
	if len(positional) != 1 {
		fmt.Fprintln(stderr, "ucr search: expected one query, e.g. ucr search \"bike lane\"")
		return 2
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireTable(db, "pages_fts"); err != nil {
		return fail(stderr, err)
	}

	hits, err := search.Pages(db, positional[0], government, *limit)
	if err != nil {
		return fail(stderr, err)
	}
	if len(hits) == 0 {
		fmt.Fprintln(stderr, "no matching pages")
		return 0
	}
	for _, h := range hits {
		date := "-"
		if h.MeetingDate.Valid {
			date = h.MeetingDate.String
		}
		fmt.Fprintf(stdout, "[%s | %s | %s | %s]\n", h.Government, h.Body, date, h.Kind)
		fmt.Fprintf(stdout, "  %s\n", h.Snippet)
		fmt.Fprintf(stdout, "  %s\n", h.Citation())
	}
	return 0
}

func runAsk(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("ask", stderr)
	dbPath := fs.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	ollamaURL := fs.String("ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL),
		"Ollama server for vector and hybrid search")
	model := fs.String("model", envOr("UCR_MODEL", defaultModel), "embedding model name")
	mode := fs.String("m", search.ModeHybrid, "keyword, vector or hybrid")
	fs.StringVar(mode, "mode", search.ModeHybrid, "keyword, vector or hybrid")
	var government string
	fs.StringVar(&government, "g", "", "only documents from this government id")
	fs.StringVar(&government, "government", "", "only documents from this government id")
	fs.StringVar(&government, "gov", "", "only documents from this government id")
	limit := fs.Int("l", 5, "number of passages to show")
	fs.IntVar(limit, "limit", 5, "number of passages to show")
	format := fs.String("f", search.FormatList, "list, table, json or csv")
	fs.StringVar(format, "format", search.FormatList, "list, table, json or csv")
	textChars := fs.Int("text-chars", search.DefaultTextChars,
		"list and table: cut text at about N characters; 0 keeps all of it")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return flagFailed(err)
	}
	if len(positional) != 1 {
		fmt.Fprintln(stderr, "ucr ask: expected one question, e.g. ucr ask \"bike lane\"")
		return 2
	}
	question := positional[0]
	if *mode != search.ModeKeyword && *mode != search.ModeVector && *mode != search.ModeHybrid {
		fmt.Fprintf(stderr, "ucr ask: unknown mode %q (keyword, vector or hybrid)\n", *mode)
		return 2
	}
	switch *format {
	case search.FormatList, search.FormatTable, search.FormatJSON, search.FormatCSV:
	default:
		fmt.Fprintf(stderr, "ucr ask: unknown format %q (list, table, json or csv)\n", *format)
		return 2
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireTable(db, "chunks_fts"); err != nil {
		return fail(stderr, err)
	}

	opts := search.Options{Mode: *mode, Model: *model, Government: government, Limit: *limit}
	if *mode != search.ModeKeyword {
		client := ollama.New(*ollamaURL, *model)
		vec, err := client.EmbedQuery(context.Background(), question)
		if err != nil {
			return fail(stderr, err)
		}
		opts.QueryVec = vec
	}

	hits, err := search.Passages(db, question, opts)
	if err != nil {
		return fail(stderr, err)
	}
	text, err := search.Render(hits, *format, *textChars, terminalWidth())
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, text)
	return 0
}

func runReport(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("report", stderr)
	dbPath := fs.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	var government string
	fs.StringVar(&government, "g", "", "only this government id")
	fs.StringVar(&government, "government", "", "only this government id")
	since := fs.String("since", "", "meeting date on or after YYYY-MM-DD")
	until := fs.String("until", "", "meeting date on or before YYYY-MM-DD")
	missing := fs.Bool("missing", false, "only documents with no posted date")
	summary := fs.Bool("summary", false, "one line per government instead")
	format := fs.String("format", "table", "table, csv, json or markdown")
	output := fs.String("o", "", "write to this file instead of stdout")
	fs.StringVar(output, "output", "", "write to this file instead of stdout")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return flagFailed(err)
	}
	if len(positional) != 1 || positional[0] != "meetings" {
		fmt.Fprintln(stderr, "ucr report: the only report is `ucr report meetings`")
		return 2
	}
	switch *format {
	case "table", "csv", "json", "markdown":
	default:
		fmt.Fprintf(stderr, "ucr report: unknown format %q (table, csv, json or markdown)\n", *format)
		return 2
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireTable(db, "documents"); err != nil {
		return fail(stderr, err)
	}

	rows, err := report.Meetings(db, report.Filter{
		Government:    government,
		Since:         *since,
		Until:         *until,
		MissingPosted: *missing,
	})
	if err != nil {
		return fail(stderr, err)
	}

	var text string
	if *summary {
		items := report.Summarize(rows)
		switch *format {
		case "json":
			text, err = marshalJSON(items)
		case "markdown":
			text = report.SummaryMarkdown(items)
		default:
			text = report.SummaryTable(items)
		}
	} else {
		switch *format {
		case "csv":
			text, err = report.ToCSV(rows)
		case "json":
			text, err = report.ToJSON(rows)
		case "markdown":
			text = report.ToMarkdown(rows, "Meeting report")
		default:
			text = report.ToTable(rows)
		}
	}
	if err != nil {
		return fail(stderr, err)
	}

	if *output != "" {
		if err := os.WriteFile(*output, []byte(text), 0o644); err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintf(stdout, "wrote %d row(s) to %s\n", len(rows), *output)
		return 0
	}
	fmt.Fprintln(stdout, text)
	return 0
}

func runGovernments(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("governments", stderr)
	sources := fs.String("sources", envOr("UCR_SOURCES", defaultSources), "path to sources.yaml")
	working := fs.Bool("working", false, "only governments with status working")
	asJSON := fs.Bool("json", false, "print full records as JSON")

	if _, err := parseArgs(fs, args); err != nil {
		return flagFailed(err)
	}
	all, err := governments.Load(*sources)
	if err != nil {
		return fail(stderr, err)
	}
	list := all
	if *working {
		list = governments.Working(all)
	}
	if list == nil {
		list = []governments.Government{} // JSON prints [] rather than null
	}
	if *asJSON {
		text, err := marshalJSON(list)
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, text)
		return 0
	}
	fmt.Fprintln(stdout, governments.Table(list))
	return 0
}

func marshalJSON(v any) (string, error) {
	return jsonout.Indent(v)
}
