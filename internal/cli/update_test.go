package cli

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// oldSchemaBytes is a database in the schema before integer keys: no document_info view.
func oldSchemaBytes(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE documents (sha256 TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// served starts a server that returns body for the database URL.
func served(t *testing.T, body []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/ucrecords.sqlite"
}

// setup writes a placeholder database that a successful update replaces.
func setup(t *testing.T) (target string, current []byte) {
	t.Helper()
	target = filepath.Join(t.TempDir(), "ucrecords.sqlite")
	current = []byte("placeholder for the database already in place")
	if err := os.WriteFile(target, current, 0o600); err != nil {
		t.Fatal(err)
	}
	return target, current
}

func TestUpdateWithMatchingChecksumReplacesTheFile(t *testing.T) {
	body, err := os.ReadFile(storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	target, _ := setup(t)
	if err := os.WriteFile(target+".sha256", []byte(digest(body)+"  ucrecords.sqlite\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	code := runUpdate([]string{"--db", target, "--url", served(t, body)}, &out, &errw)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if !strings.Contains(out.String(), "checksum verified") {
		t.Errorf("no verification message: %q", out.String())
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, body) {
		t.Error("the file was not replaced")
	}
	if _, err := os.Stat(target + ".bak"); !os.IsNotExist(err) {
		t.Error("backup left behind")
	}
}

func TestUpdateRefusesAChecksumMismatch(t *testing.T) {
	body, _ := os.ReadFile(storetest.New(t))
	target, current := setup(t)
	if err := os.WriteFile(target+".sha256", []byte(strings.Repeat("0", 64)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	code := runUpdate([]string{"--db", target, "--url", served(t, body)}, &out, &errw)
	if code != 1 || !strings.Contains(errw.String(), "checksum mismatch") {
		t.Fatalf("exit %d, stderr %q; want a checksum mismatch", code, errw.String())
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, current) {
		t.Error("the current database was changed by a failed update")
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(target), "*.part")); len(matches) != 0 {
		t.Errorf("temporary files left: %v", matches)
	}
}

func TestUpdateWarnsWhenTheChecksumFileIsMissing(t *testing.T) {
	body, _ := os.ReadFile(storetest.New(t))
	target, _ := setup(t)

	var out, errw bytes.Buffer
	code := runUpdate([]string{"--db", target, "--url", served(t, body)}, &out, &errw)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if !strings.Contains(errw.String(), "warning: no checksum file") {
		t.Errorf("no warning: %q", errw.String())
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, body) {
		t.Error("the file was not updated when only a warning was due")
	}
}

func TestUpdateRefusesAnOldSchemaDatabase(t *testing.T) {
	body := oldSchemaBytes(t)
	target, current := setup(t)

	var out, errw bytes.Buffer
	code := runUpdate([]string{"--db", target, "--url", served(t, body)}, &out, &errw)
	if code != 1 || !strings.Contains(errw.String(), "not usable") {
		t.Fatalf("exit %d, stderr %q; want the download refused", code, errw.String())
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, current) {
		t.Error("an unusable download replaced the database")
	}
}

func TestUpdateRefusesANonDatabase(t *testing.T) {
	target, current := setup(t)
	var out, errw bytes.Buffer
	code := runUpdate([]string{"--db", target, "--url", served(t, []byte("<html></html>"))}, &out, &errw)
	if code != 1 || !strings.Contains(errw.String(), "not a SQLite database") {
		t.Fatalf("exit %d, stderr %q", code, errw.String())
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, current) {
		t.Error("a non-database replaced the current one")
	}
}

func TestUpdateCreatesTheFileWhenThereIsNone(t *testing.T) {
	body, _ := os.ReadFile(storetest.New(t))
	target := filepath.Join(t.TempDir(), "new", "ucrecords.sqlite")
	var out, errw bytes.Buffer
	if code := runUpdate([]string{"--db", target, "--url", served(t, body)}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("database not created: %v", err)
	}
}
