package dbfetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// swapLock records the lock calls and whether the target was replaced while it was held.
type swapLock struct {
	target           string
	locks, unlocks   int
	oldWhenLocked    bool
	replacedOnUnlock bool
	before           []byte
}

func (l *swapLock) Lock() {
	l.locks++
	b, _ := os.ReadFile(l.target)
	l.oldWhenLocked = string(b) == string(l.before)
}

func (l *swapLock) Unlock() {
	l.unlocks++
	b, _ := os.ReadFile(l.target)
	l.replacedOnUnlock = string(b) != string(l.before)
}

func TestInstallWithLockHoldsTheLockForTheSwap(t *testing.T) {
	body, err := os.ReadFile(storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	t.Cleanup(srv.Close)
	target := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	before := []byte("the current database")
	if err := os.WriteFile(target, before, 0o644); err != nil {
		t.Fatal(err)
	}
	lock := &swapLock{target: target, before: before}
	if _, err := InstallWithLock(context.Background(), srv.URL, target, "ucr-test", io.Discard, lock); err != nil {
		t.Fatal(err)
	}
	if lock.locks != 1 || lock.unlocks != 1 {
		t.Errorf("Lock called %d times, Unlock %d; want 1 each", lock.locks, lock.unlocks)
	}
	if !lock.oldWhenLocked || !lock.replacedOnUnlock {
		t.Errorf("old file when locked = %v, replaced by unlock = %v; want the swap inside the lock",
			lock.oldWhenLocked, lock.replacedOnUnlock)
	}
}

func TestInstallWithLockUnlocksWhenTheSwapFails(t *testing.T) {
	body, err := os.ReadFile(storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	t.Cleanup(srv.Close)
	// A directory at the target cannot be replaced by a file, so the swap fails.
	target := filepath.Join(t.TempDir(), "ucrecords.sqlite")
	if err := os.MkdirAll(filepath.Join(target, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target+".bak", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target+".bak", "keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lock := &swapLock{target: target}
	if _, err := InstallWithLock(context.Background(), srv.URL, target, "ucr-test", io.Discard, lock); err == nil {
		t.Fatal("install over a directory succeeded")
	}
	if lock.locks != 1 || lock.unlocks != 1 {
		t.Errorf("Lock called %d times, Unlock %d; want 1 each", lock.locks, lock.unlocks)
	}
}
