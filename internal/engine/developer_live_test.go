//go:build gomlin_live

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/issues/providers/gitlab"
)

// This operator-invoked fixture uses one ACP turn in a disposable checkout.
// It verifies files on the host and never creates or advances a ticket.
func TestLiveDeveloperAccess(t *testing.T) {
	path := os.Getenv("GOMLIN_LIVE_CONFIG")
	if path == "" {
		t.Skip("set GOMLIN_LIVE_CONFIG to authorize one live developer turn")
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	forge, err := gitlab.NewProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	project, issue, ok := strings.Cut(os.Getenv("GOMLIN_LIVE_TICKET"), "/")
	pid, pidErr := strconv.ParseInt(project, 10, 64)
	iid, iidErr := strconv.ParseInt(issue, 10, 64)
	if !ok || pidErr != nil || iidErr != nil || pid < 1 || iid < 1 {
		t.Fatal("GOMLIN_LIVE_TICKET must be project-ID/issue-IID")
	}
	want, err := forge.Ticket(ctx, pid, iid)
	if err != nil {
		t.Fatal(err)
	}
	name, ok := cfg.Policy.Developer()
	if !ok {
		t.Fatal("server workflow has no developer")
	}
	role := cfg.Policy.Roles[name]
	dir := t.TempDir()
	if out, err := exec.CommandContext(ctx, "git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("prepare scratch checkout: %s %v", out, err)
	}
	t.Logf("Bot read project %d issue %d; opening ACP developer session", pid, iid)
	e := Engine{Cfg: cfg, Forge: forge}
	session, closeSession, err := e.openTicketAgent(ctx, dir, pid, role, cfg.Profiles[role.Agent])
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession()
	t.Log("ACP developer session configured; starting one download and issue-read check")
	_, err = session.Prompt(ctx, fmt.Sprintf(`Test the developer permissions in this empty scratch checkout. Run these commands using your normal workspace permissions. Finish after one attempt. Report any failure.
curl --fail --silent --show-error "$GOMLIN_ISSUES_URL/%d" -o issue.json
GOFLAGS=-modcacherw GOWORK=off GOMODCACHE="$PWD/modules" go mod download golang.org/x/text@v0.43.0 github.com/gomnium/gomnium@v0.0.0-20261202113104-c9649ec71ec9
`, iid))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "issue.json"))
	var got issues.Ticket
	if err != nil || json.Unmarshal(data, &got) != nil || got.ID != want.ID || got.Title != want.Title || got.Body != want.Body {
		t.Fatal("workspace file did not contain the live issue fetched by the existing bot")
	}
	for path, want := range map[string]string{
		"golang.org/x/text/@v/v0.43.0":                                     "h1:1QivrlhwAsnMOcqgOdl9my7s9OyZl8O5/UGUTJVXoWc=",
		"github.com/gomnium/gomnium/@v/v0.0.0-20261202113104-c9649ec71ec9": "h1:LmRUIC954LxW+lCo4T6E0sp+E6wwVxXIyWW9riObERM=",
	} {
		base := filepath.Join(dir, "modules/cache/download", path)
		hash, err := os.ReadFile(base + ".ziphash")
		info, statErr := os.Stat(base + ".zip")
		if err != nil || string(hash) != want || statErr != nil || info.Size() == 0 {
			t.Fatalf("cold module download missing or wrong: %s", path)
		}
	}
	t.Log("ACP developer wrote the live issue and downloaded both modules into an empty cache")
}
