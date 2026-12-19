// Package dbfetch downloads the published database and puts it in place. The ucr update command,
// the first-run download and the MCP server all use it, so a download is checked the same way
// everywhere: the checksum file beside the database must match, and the file must be a SQLite
// database in the schema this tool reads.
package dbfetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

// ChecksumSuffix names the checksum file kept beside a database: ucrecords.sqlite.sha256.
const ChecksumSuffix = ".sha256"

// sqliteMagic is the first 16 bytes of every SQLite database file.
var sqliteMagic = []byte("SQLite format 3\x00")

var hexSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Result describes a database that Install put in place.
type Result struct {
	Path     string
	SHA256   string
	Size     int64
	Verified bool // a checksum file beside the database matched
}

// Install downloads url, checks it, and puts it at target. The current file at target is kept as
// target.bak until the new one is in place. A cancelled ctx stops the download. log receives progress and warnings; callers that speak
// a protocol on stdout (the MCP server) must pass stderr. A failure leaves target as it was.
func Install(ctx context.Context, url, target, userAgent string, log io.Writer) (Result, error) {
	return InstallWithLock(ctx, url, target, userAgent, log, nil)
}

// InstallWithLock is Install, holding swap while the new file replaces the current one. A process
// whose readers open target while a download may finish (the MCP server) passes the lock they share:
// Windows cannot rename a file that another handle has open, so the swap waits until no reader has
// it. The download and its checks run without the lock, so readers wait only for the swap.
func InstallWithLock(ctx context.Context, url, target, userAgent string, log io.Writer, swap sync.Locker) (Result, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return Result{}, err
	}
	removeStalePartials(filepath.Dir(target))
	tmp, sum, size, err := fetch(ctx, url, filepath.Dir(target), userAgent, log)
	if err != nil {
		return Result{}, err
	}
	moved := false
	defer func() {
		if !moved {
			os.Remove(tmp)
		}
	}()

	verified := false
	checksumFile := target + ChecksumSuffix
	switch want, err := readChecksum(checksumFile); {
	case err == nil:
		if want != sum {
			return Result{}, fmt.Errorf("checksum mismatch: %s says %s, the download is %s; %s was not updated",
				checksumFile, want, sum, target)
		}
		verified = true
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(log, "warning: no checksum file at %s; the download is not verified\n", checksumFile)
	default:
		return Result{}, err
	}

	// Only a database in the schema this tool reads replaces the current one.
	db, err := store.Open(tmp)
	if err != nil {
		return Result{}, err
	}
	err = store.RequireCurrentSchema(db)
	db.Close()
	if err != nil {
		return Result{}, fmt.Errorf("the download is not usable: %w; %s was not updated", err, target)
	}

	if swap != nil {
		swap.Lock()
	}
	err = replaceFile(tmp, target)
	if swap != nil {
		swap.Unlock()
	}
	if err != nil {
		return Result{}, err
	}
	moved = true
	return Result{Path: target, SHA256: sum, Size: size, Verified: verified}, nil
}

// removeStalePartials deletes partial downloads left by a process that was killed mid-download. Only
// files older than an hour are removed, so a download in another process is left alone.
func removeStalePartials(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, "ucrecords-download-*.part"))
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && time.Since(fi.ModTime()) > time.Hour {
			os.Remove(m)
		}
	}
}

// fetch downloads url into a temporary file in dir. It checks that the file is a SQLite database
// and returns its path, its SHA-256 (lower-case hex) and its size. The caller renames or removes
// the file; on error nothing is left behind.
func fetch(ctx context.Context, url, dir, userAgent string, log io.Writer) (tmpPath, sum string, size int64, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", 0, fmt.Errorf("create %s: %w", dir, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("User-Agent", userAgent)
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

	fmt.Fprintf(log, "downloading %s\n", url)
	hash := sha256.New()
	progress := &progressWriter{total: resp.ContentLength, out: log}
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

// readChecksum returns the SHA-256 in a checksum file. The file holds the digest, optionally
// followed by a file name, as sha256sum writes it.
func readChecksum(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return "", fmt.Errorf("%s is empty", path)
	}
	sum := strings.ToLower(fields[0])
	if !hexSum.MatchString(sum) {
		return "", fmt.Errorf("%s does not start with a SHA-256 digest", path)
	}
	return sum, nil
}

// replaceFile puts src at dst. An existing dst is kept as dst.bak until the new file is in place,
// and is put back if that fails.
func replaceFile(src, dst string) error {
	backup := dst + ".bak"
	hadOld := false
	if _, err := os.Stat(dst); err == nil {
		hadOld = true
		if err := os.Rename(dst, backup); err != nil {
			return fmt.Errorf("move the current database aside: %w", err)
		}
	}
	if err := os.Rename(src, dst); err != nil {
		if hadOld {
			os.Rename(backup, dst)
		}
		return fmt.Errorf("put the new database in place: %w", err)
	}
	if hadOld {
		os.Remove(backup)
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
