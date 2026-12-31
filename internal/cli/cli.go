// Package cli implements the `ucr` command line. Every command here only reads: it opens the
// published database read-only and embeds a question with the ucr-embed helper or a local Ollama
// server. None of them write to the database or to the data folder.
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
	"strings"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/jsonout"
	"github.com/zippy1981/ucrecords-go/internal/report"
	"github.com/zippy1981/ucrecords-go/internal/search"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

// Version is set at build time with -ldflags "-X .../internal/cli.Version=...".
var Version = "dev"

// Defaults match the pinned values in union-county-records config.toml. Override them with
// the environment variables or the flags.
const (
	dataDirName       = ".ucrecords"
	defaultOllamaURL  = "http://127.0.0.1:11434"
	defaultModel      = "nomic-embed-text:v1.5"
	defaultSmallModel = "all-minilm"
)

// dbDefaultHelp describes where the database is looked for by default, on each platform.
const dbDefaultHelp = `$UCR_DATA_DIR/ucrecords.sqlite, or $HOME/.ucrecords/data/ucrecords.sqlite (on Windows: %USERPROFILE%\.ucrecords\data\ucrecords.sqlite)`

// defaultDBPath is the database file used when neither --db nor UCR_DB is set:
// <home>/.ucrecords/data/ucrecords.sqlite. On Windows the home is %USERPROFILE%.
func defaultDBPath() string {
	return filepath.Join(ucrecordsDataDir(), "ucrecords.sqlite")
}

// dataDirEnv names the folder that holds the database. It is used as given, so a host can keep
// the database outside its web root whatever HOME is.
const dataDirEnv = "UCR_DATA_DIR"

// ucrecordsDataDir is UCR_DATA_DIR when it is set, else <home>/.ucrecords/data. Without a home
// directory (a container with no HOME, say) it is a relative folder of the same shape.
func ucrecordsDataDir() string {
	if dir := os.Getenv(dataDirEnv); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(dataDirName, "data")
	}
	return filepath.Join(home, dataDirName, "data")
}

// ensureHomeFolder creates ~/.ucrecords/data if it is missing, on every run. If that fails the
// command still runs; a warning says why.
func ensureHomeFolder(stderr io.Writer) {
	dir := ucrecordsDataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(stderr, "warning: cannot create %s: %v; continuing without it\n", dir, err)
	}
}

// usage returns the help text, with the platform-specific default database path filled in.
func usage() string {
	return fmt.Sprintf(usageTemplate, dbDefaultHelp)
}

const usageTemplate = `ucr: read-only search and reports over the published ucrecords database

Usage:
  ucr ask <question> [-m keyword|vector|hybrid] [-g ID] [-k KIND]... [--since DATE] [--until DATE]
                     [-l N] [-f list|table|json|csv] [--text-chars N] [--db PATH]
                     [--ollama-url URL] [--model NAME]
  ucr search <query>   the same as ask, with the same options and output
  ucr report meetings [-g ID] [--since DATE] [--until DATE] [--missing] [--summary]
                      [--format table|csv|json|markdown] [-o FILE] [--db PATH]
  ucr governments [--db PATH] [--working] [--json]
  ucr mcp [--admin] [--db PATH] [--no-fetch]
             serve the database to an MCP client over stdio (see the README)
  ucr rpc [--db PATH] [--ollama-url URL] [--model NAME]
             JSON-RPC 2.0, one request per line on stdin, one reply per line on stdout:
             search_passages, report_meetings, list_governments, ping. Never downloads.
  ucr update [--db PATH] [--url URL]
             download the published database over the current one. A checksum file
             next to it (ucrecords.sqlite.sha256) must match, or a warning says it is missing.
  ucr model
             download the ucr-embed helper's model file (262 MB), for vector and hybrid
             search without Ollama. ucr mcp does this by itself when a search needs it.
  ucr version

Environment (flags override these):
  UCR_DB          database file. Default: %s
  UCR_OLLAMA_URL  Ollama server for vector search (default http://127.0.0.1:11434). A server
                  named here or with --ollama-url is used even when the ucr-embed helper is there.
  UCR_MODEL       embedding model                 (default nomic-embed-text:v1.5)
  UCR_EMBED_HELPER  the ucr-embed helper, which embeds a question without Ollama; "off" for none.
                  Default: beside ucr
  UCR_EMBED_MODEL   the helper's model file. Default, under the home folder:
                  .ucrecords/models/nomic-embed-text-v1.5.f16.gguf

Exit codes: 0 success, 1 runtime error, 2 usage error.
`

// dbFlagHelp is the help text for --db.
var dbFlagHelp = "database file; env UCR_DB. Default: " + dbDefaultHelp

// Run executes one command and returns its exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	ensureHomeFolder(stderr)
	if len(args) == 0 {
		fmt.Fprint(stderr, usage())
		return 2
	}
	var code int
	switch args[0] {
	case "search":
		code = runPassages("search", args[1:], stdout, stderr)
	case "ask":
		code = runPassages("ask", args[1:], stdout, stderr)
	case "report":
		code = runReport(args[1:], stdout, stderr)
	case "governments":
		code = runGovernments(args[1:], stdout, stderr)
	case "update":
		code = runUpdate(args[1:], stdout, stderr)
	case "model":
		code = runModel(args[1:], stdout, stderr)
	case "mcp":
		code = runMCP(args[1:], stderr)
	case "rpc":
		code = runRPC(args[1:], os.Stdin, stdout, stderr)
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

// stringList is a flag that can be repeated: -k minutes -k agenda.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// passageOptions are the flags ask and search share.
type passageOptions struct {
	dbPath     string
	ollamaURL  string
	model      string
	smallModel string
	mode       string
	format     string
	government string
	kinds      stringList
	since      string
	until      string
	limit      int
	textChars  int
	// wholeDocument: keyword search over whole pages (UCR_SEARCH_WHOLE_DOCUMENT, default on).
	wholeDocument bool
}

// runPassages is the command behind both ask and search. The two take the same options and print
// the same output; only the name in the error messages differs.
func runPassages(name string, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet(name, stderr)
	var o passageOptions
	fs.StringVar(&o.dbPath, "db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	fs.StringVar(&o.ollamaURL, "ollama-url", envOr("UCR_OLLAMA_URL", defaultOllamaURL),
		"Ollama server for vector and hybrid search")
	fs.StringVar(&o.model, "model", envOr("UCR_MODEL", defaultModel), "embedding model name")
	fs.StringVar(&o.smallModel, "small-model", envOr("UCR_SMALL_MODEL", defaultSmallModel),
		"the small embedding model, used when the default model is not available and the database has its run")
	fs.StringVar(&o.mode, "m", "", "keyword, vector or hybrid (default hybrid; keyword when no embedding model is found)")
	fs.StringVar(&o.mode, "mode", "", "keyword, vector or hybrid")
	fs.StringVar(&o.government, "g", "", "only documents from these governments: an id or name, any case or accent; comma-separated for several")
	fs.StringVar(&o.government, "government", "", "only documents from these governments (comma-separated)")
	fs.StringVar(&o.government, "gov", "", "only documents from these governments (comma-separated)")
	fs.Var(&o.kinds, "k", "only this kind of document; repeatable (for example -k minutes -k agenda)")
	fs.Var(&o.kinds, "kind", "only this kind of document; repeatable")
	fs.StringVar(&o.since, "since", "", "meeting date on or after YYYY-MM-DD")
	fs.StringVar(&o.until, "until", "", "meeting date on or before YYYY-MM-DD")
	fs.IntVar(&o.limit, "l", 5, "number of passages to show")
	fs.IntVar(&o.limit, "limit", 5, "number of passages to show")
	fs.StringVar(&o.format, "f", search.FormatList, "list, table, json or csv")
	fs.StringVar(&o.format, "format", search.FormatList, "list, table, json or csv")
	fs.IntVar(&o.textChars, "text-chars", search.DefaultTextChars,
		"list and table: cut text at about N characters; 0 keeps all of it")
	fs.BoolVar(&o.wholeDocument, "whole-document", search.WholeDocumentFromEnv(os.Getenv),
		"keyword search over every page's full text, one passage per document; false searches chunks (env "+search.WholeDocumentEnv+", default true)")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return flagFailed(err)
	}
	dbExplicit := flagSet(fs, "db") || os.Getenv("UCR_DB") != ""
	if len(positional) != 1 {
		fmt.Fprintf(stderr, "ucr %s: expected one query, e.g. ucr %s \"bike lane\"\n", name, name)
		return 2
	}
	query := positional[0]
	modeGiven := o.mode != ""
	if !modeGiven {
		o.mode = search.ModeHybrid
	}
	if o.mode != search.ModeKeyword && o.mode != search.ModeVector && o.mode != search.ModeHybrid {
		fmt.Fprintf(stderr, "ucr %s: unknown mode %q (keyword, vector or hybrid)\n", name, o.mode)
		return 2
	}
	switch o.format {
	case search.FormatList, search.FormatTable, search.FormatJSON, search.FormatCSV:
	default:
		fmt.Fprintf(stderr, "ucr %s: unknown format %q (list, table, json or csv)\n", name, o.format)
		return 2
	}
	for _, k := range o.kinds {
		if !search.IsDocumentKind(k) {
			fmt.Fprintf(stderr, "ucr %s: unknown kind %q (%s)\n", name, k,
				strings.Join(search.DocumentKinds, ", "))
			return 2
		}
	}
	for flagName, value := range map[string]string{"--since": o.since, "--until": o.until} {
		if value != "" {
			if _, err := time.Parse("2006-01-02", value); err != nil {
				fmt.Fprintf(stderr, "ucr %s: %s wants a date as YYYY-MM-DD, got %q\n", name, flagName, value)
				return 2
			}
		}
	}

	db, err := openDatabase(o.dbPath, dbExplicit, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireCurrentSchema(db); err != nil {
		return fail(stderr, err)
	}

	embedder := embedConfig(fs, o.ollamaURL)
	if !modeGiven && o.mode != search.ModeKeyword {
		// No mode was asked for: use hybrid when an embedding model is there, else keyword. With no
		// model named, the small run is the fallback when the database has it and its model answers.
		modelGiven := flagSet(fs, "model") || os.Getenv("UCR_MODEL") != ""
		if reason := embedder.ModelReason(context.Background(), o.model); reason != "" {
			if !modelGiven && store.HasEmbeddingRun(db, o.smallModel) &&
				embedder.ModelReason(context.Background(), o.smallModel) == "" {
				fmt.Fprintf(stderr, "default model not available (%s); using the small run %s\n", reason, o.smallModel)
				o.model = o.smallModel
			} else {
				fmt.Fprintf(stderr, "no embedding model found: %s; reverting to keyword search\n", reason)
				o.mode = search.ModeKeyword
			}
		}
	}

	governments, err := store.ResolveGovernments(db, o.government)
	if err != nil {
		return fail(stderr, err)
	}
	opts := search.Options{
		Mode:  o.mode,
		Model: o.model,
		Filters: search.Filters{
			Governments: governments,
			Kinds:       o.kinds,
			Since:       o.since,
			Until:       o.until,
		},
		Limit:         o.limit,
		WholeDocument: o.wholeDocument,
	}
	if o.mode != search.ModeKeyword {
		vec, err := embedder.Query(context.Background(), o.model, query)
		switch {
		case err == nil:
			opts.QueryVec = vec
		case modeGiven:
			return fail(stderr, err)
		default:
			// Hybrid was the default, not a request: keyword results are better than none.
			fmt.Fprintf(stderr, "could not embed the question: %v; reverting to keyword search\n", err)
			opts.Mode = search.ModeKeyword
		}
	}

	hits, err := search.Passages(db, query, opts)
	if err != nil {
		return fail(stderr, err)
	}
	text, err := search.Render(hits, o.format, o.textChars, terminalWidth())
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

	db, err := openDatabase(*dbPath, flagSet(fs, "db") || os.Getenv("UCR_DB") != "", stderr)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireCurrentSchema(db); err != nil {
		return fail(stderr, err)
	}

	governments, err := store.ResolveGovernments(db, government)
	if err != nil {
		return fail(stderr, err)
	}
	rows, err := report.Meetings(db, report.Filter{
		Governments:   governments,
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

func marshalJSON(v any) (string, error) {
	return jsonout.Indent(v)
}

// runInDatabase reports whether the database has an embedding run for the model.
