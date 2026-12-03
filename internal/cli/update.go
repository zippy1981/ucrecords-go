package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zippy1981/ucrecords-go/internal/store"
)

// checksumSuffix names the checksum file kept beside a database: ucrecords.sqlite.sha256.
const checksumSuffix = ".sha256"

var hexSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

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

func runUpdate(args []string, stdout, stderr io.Writer) int {
	flags := newFlagSet("update", stderr)
	dbPath := flags.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	url := flags.String("url", databaseURL, "where to download the database from")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}
	target := *dbPath
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fail(stderr, err)
	}

	tmp, sum, size, err := fetchDatabase(*url, filepath.Dir(target), stderr)
	if err != nil {
		return fail(stderr, err)
	}
	moved := false
	defer func() {
		if !moved {
			os.Remove(tmp)
		}
	}()

	checksumFile := target + checksumSuffix
	switch want, err := readChecksum(checksumFile); {
	case err == nil:
		if want != sum {
			return fail(stderr, fmt.Errorf("checksum mismatch: %s says %s, the download is %s; %s was not updated",
				checksumFile, want, sum, target))
		}
		fmt.Fprintf(stdout, "checksum verified against %s\n", checksumFile)
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(stderr, "warning: no checksum file at %s; the download is not verified\n", checksumFile)
	default:
		return fail(stderr, err)
	}

	// Only a database in the schema this tool reads replaces the current one.
	db, err := store.Open(tmp)
	if err != nil {
		return fail(stderr, err)
	}
	err = store.RequireCurrentSchema(db)
	db.Close()
	if err != nil {
		return fail(stderr, fmt.Errorf("the download is not usable: %w; %s was not updated", err, target))
	}

	if err := replaceFile(tmp, target); err != nil {
		return fail(stderr, err)
	}
	moved = true
	fmt.Fprintf(stdout, "updated %s (%d MB, sha256 %s)\n", target, size>>20, sum)
	return 0
}
