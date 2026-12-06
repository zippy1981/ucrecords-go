package cli

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/zippy1981/ucrecords-go/internal/dbfetch"
	"github.com/zippy1981/ucrecords-go/internal/store"
	"golang.org/x/term"
)

// databaseURL is the published database. A variable so tests can point it at a local server.
var databaseURL = "https://ucrecords.zippysoft.us/ucrecords.sqlite"

// stdinTerminal reports whether stdin is a terminal, so a prompt can be answered. A variable so
// tests can say it is or is not one.
var stdinTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// promptIn is where the answer to the download prompt is read from.
var promptIn io.Reader = os.Stdin

// userAgent identifies this tool to the download server.
func userAgent() string { return "ucr/" + Version }

// openDatabase opens the database at path. When it is missing and the user did not name a database
// (explicit is false), it offers to download the published one. Without a terminal to answer on it
// does not prompt; it says how to get the database instead.
func openDatabase(path string, explicit bool, stderr io.Writer) (*sql.DB, error) {
	db, err := store.Open(path)
	if err == nil || !errors.Is(err, store.ErrNoDatabase) {
		return db, err
	}
	if explicit {
		return nil, fmt.Errorf("%w; build it with `ucrecords serve` first", err)
	}
	if !stdinTerminal() {
		return nil, fmt.Errorf("%w\nto download the published database, run ucr in a terminal, or download %s and pass --db",
			err, databaseURL)
	}
	fmt.Fprintf(stderr, "No database at %s.\nDownload the published database from %s? [y/N] ", path, databaseURL)
	answer, _ := bufio.NewReader(promptIn).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return nil, fmt.Errorf("%w; not downloaded", err)
	}
	res, err := dbfetch.Install(context.Background(), databaseURL, path, userAgent(), stderr)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(stderr, "saved %s (%d MB)\n", res.Path, res.Size>>20)
	return store.Open(path)
}

// flagSet reports whether a flag was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
