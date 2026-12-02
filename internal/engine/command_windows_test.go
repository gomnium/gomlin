package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsVerificationUsesGitShell(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "working tree with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	script := `printf 'one two\n' > result && test -f result && cat result && printf 'error stream' >&2`
	out, err := verifyCommand(t.Context(), dir, script)
	if err != nil || out != "one two\nerror stream" {
		t.Fatalf("verification output %q, error %v", out, err)
	}
}
