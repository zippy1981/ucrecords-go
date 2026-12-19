package mcpserver

import (
	"path/filepath"
	"testing"

	"github.com/zippy1981/ucrecords-go/internal/storetest"
)

// An open database holds off the swap until the call releases it, so a download never renames
// the file while a handle has it open (Windows refuses that).
func TestAnOpenDatabaseHoldsOffTheSwap(t *testing.T) {
	svc := newService(Config{DBPath: storetest.New(t)})
	db, release, err := svc.open()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	if svc.dbLock.TryLock() {
		t.Fatal("the swap could take the lock while a call had the database open")
	}
	release()
	release() // a second release is harmless
	if !svc.dbLock.TryLock() {
		t.Fatal("the swap could not take the lock after the call released the database")
	}
	svc.dbLock.Unlock()
}

// A failed open does not keep the read lock, or no download could ever be put in place.
func TestAFailedOpenDoesNotHoldTheLock(t *testing.T) {
	for name, path := range map[string]string{
		"missing":    filepath.Join(t.TempDir(), "absent.sqlite"),
		"old schema": oldDatabase(t),
	} {
		svc := newService(Config{DBPath: path})
		if _, _, err := svc.open(); err == nil {
			t.Fatalf("%s: open succeeded", name)
		}
		if !svc.dbLock.TryLock() {
			t.Fatalf("%s: a failed open kept the read lock", name)
		}
		svc.dbLock.Unlock()
	}
}

func oldDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.sqlite")
	createOld(t, path)
	return path
}
