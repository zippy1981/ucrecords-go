package cli

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// sqliteMagic is the first 16 bytes of every SQLite database file.
var sqliteMagic = []byte("SQLite format 3\x00")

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
	if err := download(databaseURL, path, stderr); err != nil {
		return nil, err
	}
	return store.Open(path)
}

// download fetches the database into a temporary file beside dest, checks that it is a SQLite
// database, and renames it into place. A failure leaves nothing at dest.
func download(url, dest string, stderr io.Writer) error {
	tmpPath, _, n, err := fetchDatabase(url, filepath.Dir(dest), stderr)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("save %s: %w", dest, err)
	}
	fmt.Fprintf(stderr, "saved %s (%d MB)\n", dest, n>>20)
	return nil
}

// fetchDatabase downloads url into a temporary file in dir. It checks that the file is a SQLite
// database and returns its path, its SHA-256 (lower-case hex) and its size. The caller renames or
// removes the file; on error nothing is left behind.
func fetchDatabase(url, dir string, stderr io.Writer) (tmpPath, sum string, size int64, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", 0, fmt.Errorf("create %s: %w", dir, err)
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("User-Agent", "ucr/"+Version)
	client := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 60 * time.Second,
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(dir, "ucrecords-download-*.part")
	if err != nil {
		return "", "", 0, fmt.Errorf("create a file in %s: %w", dir, err)
	}
	defer func() {
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()

	fmt.Fprintf(stderr, "downloading %s\n", url)
	hash := sha256.New()
	progress := &progressWriter{total: resp.ContentLength, out: stderr}
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.TeeReader(resp.Body, progress))
	if err != nil {
		return "", "", 0, fmt.Errorf("download %s: %w", url, err)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return "", "", 0, fmt.Errorf("download %s: got %d bytes, expected %d", url, n, resp.ContentLength)
	}
	if err := checkSQLite(tmp); err != nil {
		return "", "", 0, fmt.Errorf("download %s: %w", url, err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", 0, err
	}
	return tmp.Name(), hex.EncodeToString(hash.Sum(nil)), n, nil
}

// checkSQLite reads the file's first bytes and reports an error unless they are the SQLite header.
func checkSQLite(f *os.File) error {
	head := make([]byte, len(sqliteMagic))
	if _, err := f.ReadAt(head, 0); err != nil {
		return fmt.Errorf("not a SQLite database: %w", err)
	}
	if !bytes.Equal(head, sqliteMagic) {
		return errors.New("not a SQLite database")
	}
	return nil
}

// progressWriter reports every 64 MB, so a long download shows it is still going.
type progressWriter struct {
	total   int64
	written int64
	next    int64
	out     io.Writer
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.written += int64(len(b))
	const step = 64 << 20
	for p.written >= p.next+step {
		p.next += step
		if p.total > 0 {
			fmt.Fprintf(p.out, "  %d of %d MB\n", p.next>>20, p.total>>20)
		} else {
			fmt.Fprintf(p.out, "  %d MB\n", p.next>>20)
		}
	}
	return len(b), nil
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
