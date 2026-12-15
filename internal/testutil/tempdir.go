// Package testutil holds helpers shared by tests.
package testutil

import (
	"os"
	"testing"
	"time"
)

// TempDir returns a temporary directory that is removed after the test.
//
// Unlike t.TempDir, removal retries for a short while and never fails the
// test: on Windows, SQLite's -wal/-shm files can stay locked for a few
// milliseconds after the last connection closes (file indexing and
// antivirus scanners hold new files briefly), which makes t.TempDir's
// cleanup fail tests whose assertions all passed. Register store cleanups
// after calling this so they run first.
func TempDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "pulse-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		for i := 0; i < 20; i++ {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("leaving temp dir %s: %v", dir, err)
	})
	return dir
}
