package cli

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/store"
	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// serve starts a server that answers every request with body and counts the requests.
func serve(t *testing.T, body []byte, status int) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("User-Agent") == "" {
			t.Error("request has no User-Agent")
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// interactive sets up a terminal that answers answer to the prompt, and points the download at url.
func interactive(t *testing.T, url, answer string, terminal bool) {
	t.Helper()
	oldURL, oldTerm, oldIn := databaseURL, stdinTerminal, promptIn
	databaseURL = url
	stdinTerminal = func() bool { return terminal }
	promptIn = strings.NewReader(answer)
	t.Cleanup(func() { databaseURL, stdinTerminal, promptIn = oldURL, oldTerm, oldIn })
}

func sqliteBytes(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMissingDefaultDatabaseIsDownloadedWhenAccepted(t *testing.T) {
	body := sqliteBytes(t)
	srv, hits := serve(t, body, http.StatusOK)
	interactive(t, srv.URL, "y\n", true)

	dest := filepath.Join(t.TempDir(), "data", "ucrecords.sqlite")
	var errw bytes.Buffer
	db, err := openDatabase(dest, false, &errw)
	if err != nil {
		t.Fatalf("openDatabase: %v\n%s", err, errw.String())
	}
	defer db.Close()
	if err := store.RequireCurrentSchema(db); err != nil {
		t.Errorf("downloaded database not usable: %v", err)
	}
	if *hits != 1 {
		t.Errorf("requests = %d, want 1", *hits)
	}
	if !strings.Contains(errw.String(), "Download the published database") {
		t.Errorf("no prompt shown: %q", errw.String())
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), "*.part")); len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}

func TestDeclinedDownloadMakesNoRequest(t *testing.T) {
	srv, hits := serve(t, sqliteBytes(t), http.StatusOK)
	interactive(t, srv.URL, "n\n", true)

	dest := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	var errw bytes.Buffer
	_, err := openDatabase(dest, false, &errw)
	if !errors.Is(err, store.ErrNoDatabase) {
		t.Fatalf("error = %v, want no database", err)
	}
	if *hits != 0 {
		t.Errorf("requests = %d after a no; want 0", *hits)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Error("a file was created after a no")
	}
}

func TestNoPromptWithoutATerminal(t *testing.T) {
	srv, hits := serve(t, sqliteBytes(t), http.StatusOK)
	interactive(t, srv.URL, "y\n", false)

	var errw bytes.Buffer
	_, err := openDatabase(filepath.Join(t.TempDir(), "ucrecords.sqlite"), false, &errw)
	if err == nil || !strings.Contains(err.Error(), "--db") {
		t.Fatalf("error = %v, want a hint to pass --db", err)
	}
	if *hits != 0 || errw.Len() != 0 {
		t.Errorf("prompted or downloaded without a terminal: requests %d, stderr %q", *hits, errw.String())
	}
}

func TestNamedDatabaseIsNeverDownloaded(t *testing.T) {
	srv, hits := serve(t, sqliteBytes(t), http.StatusOK)
	interactive(t, srv.URL, "y\n", true)

	var errw bytes.Buffer
	_, err := openDatabase(filepath.Join(t.TempDir(), "mine.sqlite"), true, &errw)
	if !errors.Is(err, store.ErrNoDatabase) {
		t.Fatalf("error = %v, want no database", err)
	}
	if *hits != 0 {
		t.Errorf("a named database was downloaded (%d requests)", *hits)
	}
}

func TestDownloadRejectsANonDatabase(t *testing.T) {
	srv, _ := serve(t, []byte("<html>not a database</html>"), http.StatusOK)
	interactive(t, srv.URL, "y\n", true)

	dir := t.TempDir()
	dest := filepath.Join(dir, "ucrecords.sqlite")
	var errw bytes.Buffer
	_, err := openDatabase(dest, false, &errw)
	if err == nil || !strings.Contains(err.Error(), "not a SQLite database") {
		t.Fatalf("error = %v, want a not-a-database error", err)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Error("a non-database was saved")
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}

func TestDownloadReportsHTTPErrors(t *testing.T) {
	srv, _ := serve(t, []byte("gone"), http.StatusNotFound)
	interactive(t, srv.URL, "y\n", true)

	var errw bytes.Buffer
	_, err := openDatabase(filepath.Join(t.TempDir(), "ucrecords.sqlite"), false, &errw)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("error = %v, want HTTP 404", err)
	}
}
