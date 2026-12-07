package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

// runGovernments lists the governments in the database (ucr governments).
func runGovernments(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("governments", stderr)
	dbPath := fs.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	working := fs.Bool("working", false, "only governments with status working")
	asJSON := fs.Bool("json", false, "print full records as JSON")
	if _, err := parseArgs(fs, args); err != nil {
		return flagFailed(err)
	}

	dbExplicit := flagSet(fs, "db") || os.Getenv("UCR_DB") != ""
	db, err := openDatabase(*dbPath, dbExplicit, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	defer db.Close()
	if err := store.RequireCurrentSchema(db); err != nil {
		return fail(stderr, err)
	}
	list, err := store.Governments(db, *working)
	if err != nil {
		return fail(stderr, err)
	}
	if list == nil {
		list = []store.Government{} // JSON prints [] rather than null
	}
	if *asJSON {
		text, err := marshalJSON(list)
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, text)
		return 0
	}
	fmt.Fprintln(stdout, governmentsTable(list))
	return 0
}

// governmentsTable is a plain-text table of the governments with a footer count.
func governmentsTable(list []store.Government) string {
	cols := []string{"id", "type", "platform", "status", "verify", "index_url"}
	rows := [][]string{cols}
	working := 0
	for _, g := range list {
		verify := "false"
		if g.Verify {
			verify = "true"
		}
		if g.Status == store.StatusWorking {
			working++
		}
		rows = append(rows, []string{g.ID, g.Type, g.Platform, g.Status, verify, g.IndexURL})
	}
	widths := make([]int, len(cols))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], len(cell))
		}
	}
	var lines []string
	for n, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = cell + strings.Repeat(" ", widths[i]-len(cell))
		}
		lines = append(lines, strings.TrimRight(strings.Join(cells, "  "), " "))
		if n == 0 {
			lines = append(lines, strings.Repeat("-", len(lines[0])))
		}
	}
	lines = append(lines, "", fmt.Sprintf("%d governments, %d working", len(list), working))
	return strings.Join(lines, "\n")
}
