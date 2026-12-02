package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFailedJournalUpdatePreservesPreviousSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journals", "publication.json")
	for _, rev := range []int{1, 2} {
		if err := WriteJSON(path, map[string]int{"step": rev}); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteJSON(path, make(chan int)); err == nil {
		t.Fatal("unencodable journal update succeeded")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if json.Unmarshal(b, &v) != nil || v["step"] != 2 {
		t.Fatalf("lost last complete snapshot: %s", b)
	}
	fi, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0600 {
		t.Fatalf("journal permissions: %v %v", fi, err)
	}
}
