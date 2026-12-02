package agent

import (
	"github.com/gomnium/gomlin/internal/config"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDiscoverNestedGitSkillsAndRefreshSnapshots(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_COMMITTER_NAME=Fixture", "GIT_AUTHOR_EMAIL=f@local", "GIT_COMMITTER_EMAIL=f@local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	write := func(path, value string) {
		t.Helper()
		f := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	write("development/smoke-test/SKILL.md", "first")
	write("ignored/README.md", "readme")
	if err := os.Symlink("/etc/passwd", filepath.Join(repo, "ignored/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "fixture")
	cfg := config.Config{StateDir: t.TempDir(), SkillSources: map[string]config.SkillSource{"shared": {Repository: repo, Ref: "main"}}}
	var catalog Catalog
	first, err := catalog.Discover(t.Context(), cfg, nil)
	if err != nil || len(first) != 1 || first["shared/development/smoke-test"] != "first" {
		t.Fatal(first, err)
	}
	write("development/smoke-test/SKILL.md", "next")
	write("admin/tag/SKILL.md", "admin")
	run("add", ".")
	run("commit", "-m", "update")
	next, err := catalog.Discover(t.Context(), cfg, nil)
	if err != nil || next["shared/admin/tag"] != "admin" || next["shared/development/smoke-test"] != "next" || first["shared/development/smoke-test"] != "first" {
		t.Fatal(first, next, err)
	}
	if _, err = catalog.Discover(t.Context(), cfg, next); err == nil {
		t.Fatal("accepted duplicate identifier")
	}
}
