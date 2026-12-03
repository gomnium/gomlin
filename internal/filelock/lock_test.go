package filelock

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExclusiveUntilClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	open := func() *os.File {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	first, next := open(), open()
	if err := Try(first); err != nil {
		t.Fatal(err)
	}
	if err := Try(next); err == nil {
		t.Fatal("second handle acquired an already-held lock")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Try(next); err != nil {
		t.Fatalf("lock stayed held after close: %v", err)
	}
}
