package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
)

func TestRoleLoadsSelectedSkillsFromPinnedGitAndLocalDirectory(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = repo
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, b)
		}
		return strings.TrimSpace(string(b))
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "SKILL.md"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("pinned instructions")
	git("add", "SKILL.md")
	git("commit", "-qm", "first")
	ref := git("rev-parse", "HEAD")
	write("local instructions")
	git("commit", "-qam", "second")
	c := config.Config{Skills: map[string]config.Skill{
		"local": {Path: repo}, "pinned": {Repository: repo, Ref: ref, Path: "SKILL.md"},
	}}
	all, err := ReadSkills(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	got := Instructions(config.Role{Skills: []string{"pinned", "local"}}, all)
	if !strings.Contains(got, "Skill pinned\npinned instructions") || !strings.HasSuffix(got, "Skill local\nlocal instructions\n") {
		t.Fatal(got)
	}
	if got := Instructions(config.Role{Skills: []string{"local"}}, all); strings.Contains(got, "pinned") {
		t.Fatal(got)
	}
}

func TestInvalidSkillStopsRoleSetup(t *testing.T) {
	for _, tc := range []struct{ name, content string }{{"empty", " \n"}, {"oversize", strings.Repeat("x", (256<<10)+1)}} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "SKILL.md")
			if err := os.WriteFile(file, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := ReadSkills(t.Context(), config.Config{Skills: map[string]config.Skill{"planner-rules": {Path: file}}})
			if err == nil || !strings.Contains(err.Error(), "planner-rules") {
				t.Fatalf("missing skill diagnostic: %v", err)
			}
		})
	}
}
