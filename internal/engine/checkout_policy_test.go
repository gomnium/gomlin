package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

func TestCheckoutsContainProjectInstructionsAndPolicyChangesApplyAtAdmission(t *testing.T) {
	cfg, f := repairFixture(t, []string{"dev"}, 1)
	cfg.MaxTickets, cfg.MaxRunners = 2, 2
	ctx := t.Context()
	repo := f.project.Clone
	const instructions = "Read docs/index.md before editing."
	for path, text := range map[string]string{"AGENTS.md": instructions, "docs/index.md": "Project guide"} {
		p := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"git", "add", "AGENTS.md", "docs/index.md"}, {"git", "commit", "-m", "project instructions"}} {
		if _, err := command(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Policy.Roles["plan"] = config.Role{Kind: "planner", Agent: "test"}
	cfg.Policy.Planner = "plan"
	f.project.Policy = cfg.Policy
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	planner := NewPlanner(e)
	defer planner.Stop()
	session, err := planner.Open(ctx, f.project.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := planner.get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	conversation.wg.Wait()
	session, err = planner.Get(session.ID)
	if err != nil || !session.Connected || session.Error != "" {
		t.Fatalf("open planner %+v: %v", session, err)
	}
	readInstructions := func(root string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
		if err != nil || string(b) != instructions {
			t.Fatalf("checkout instructions %q: %v", b, err)
		}
		b, err = os.ReadFile(filepath.Join(root, "docs", "index.md"))
		if err != nil || string(b) != "Project guide" {
			t.Fatalf("linked topic %q: %v", b, err)
		}
	}
	readInstructions(conversation.dir)
	if err := planner.Close(session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(conversation.dir); !os.IsNotExist(err) {
		t.Fatalf("planner checkout after close: %v", err)
	}
	add := func(id int64) {
		f.tickets[id] = issues.Ticket{ID: id, Title: "Unclear request", Body: "Ask before starting", State: "opened", Labels: []string{issues.Ready}}
	}
	scan := func() {
		t.Helper()
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	add(1)
	scan()
	// The first issue is waiting for input and still owns the single slot.
	add(2)
	f.project.Policy.Verify = "make check-new"
	scan()
	rows, err := db.QueryRun().All(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("runs %v %v", rows, err)
	}
	for _, r := range rows {
		switch r.IssueID {
		case 1:
			if r.Status != Waiting {
				t.Fatal(r.Status)
			}
		case 2:
			if r.Status != Queued || r.Policy != "" {
				t.Fatal("second ticket was admitted too early")
			}
		default:
			t.Fatal(r.IssueID)
		}
	}
	f.project.Policy.MaxTickets, f.project.Policy.MaxRunners = 2, 2
	scan()
	rows, err = db.QueryRun().All(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("runs %v %v", rows, err)
	}
	want := map[int]string{1: cfg.Policy.Verify, 2: "make check-new"}
	for _, r := range rows {
		var snap Snapshot
		if err := json.Unmarshal([]byte(r.Policy), &snap); err != nil {
			t.Fatal(err)
		}
		if r.Status != Waiting || snap.Policy.Verify != want[r.IssueID] {
			t.Fatalf("issue %d status %s, verify %q", r.IssueID, r.Status, snap.Policy.Verify)
		}
		readInstructions(e.workspace(&r))
	}
}
