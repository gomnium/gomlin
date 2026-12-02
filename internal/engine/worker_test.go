package engine

import (
	"context"
	"encoding/json"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualWorkerUsesProjectSkillsWithoutGitOrTickets(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{StateDir: t.TempDir(), MaxRunners: 1, Profiles: map[string]config.Profile{"test": {Provider: "local", Command: []string{exe, "-test.run=^TestWorkflowAdapter$", "--", "fixture-adapter"}}}}
	cfg.Policy = config.Policy{MaxRunners: 1, Roles: map[string]config.Role{"archivist": {Kind: "worker", Agent: "test"}}}
	cfg.WorkerTasks = map[string]config.WorkerTask{"classify": {Workflow: []string{"archivist"}, Instruction: "Describe the item"}}
	project := config.Policy{MaxRunners: 1, WorkerFlows: map[string][]string{"classify": {"local-role"}}, Roles: map[string]config.Role{"local-role": {Kind: "worker", Agent: "test", Skills: []string{"unused-fallback"}, SkillsByTask: map[string][]string{"classify": {"project-rules"}}}}}
	db, err := model.Open(t.Context(), cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e := &Engine{Cfg: cfg, Store: db, ctx: t.Context(), settings: cfg, projects: []issues.Project{{ID: 45, Policy: project, Skills: map[string]string{"project-rules": "worker-skill-fixture"}}}}
	if err := e.StartWorker("classify", 45, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.StartWorker("classify", 45, ""); err == nil {
		t.Fatal("concurrent duplicate admitted")
	}
	e.Wait()
	got, err := e.WorkerStatus("classify", 45)
	if err != nil || got.Status != "done" || got.Result != "worker fixture result" || got.Completed != 1 {
		t.Fatal(got, err)
	}
	r := model.Run{TicketKey: "45/1", ProjectID: 45, IssueID: 1, Title: "Waiting", Status: Waiting}
	if err = r.Create(t.Context(), db.Client); err != nil {
		t.Fatal(err)
	}
	if err = e.StartWorker("classify", 45, ""); err == nil {
		t.Fatal("worker took a slot reserved by a waiting ticket")
	}
	if _, err := os.Stat(filepath.Join(cfg.StateDir, "checkouts")); !os.IsNotExist(err) {
		t.Fatal("worker created a ticket checkout")
	}
}

func TestWorkerReplaysPendingDecisionAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "connector")
	err := os.WriteFile(script, []byte(`#!/bin/sh
set -eu
dir=$1
body=$(cat)
case "$2" in
 next) case "$body" in *'"cursor":"1"'*) echo '{}';; *) echo '{"id":"doc","cursor":"1","input":{"text":"PDF"}}';; esac ;;
 apply) printf '%s\n' "$body" >> "$dir/applied"; test -f "$dir/ready" ;;
esac
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "journal.json")
	task := config.WorkerTask{Connector: []string{script, dir}, BatchSize: 3}
	calls := 0
	ask := func(_ context.Context, item json.RawMessage) (string, error) { calls++; return "tags", nil }
	var j workerJournal
	if err := runWorker(t.Context(), path, task, &j, ask); err == nil {
		t.Fatal("expected failure")
	}
	j, err = readWorker(path)
	if err != nil || j.Pending == nil || j.Completed != 0 {
		t.Fatal(j, err)
	}
	if err = os.WriteFile(filepath.Join(dir, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = runWorker(t.Context(), path, task, &j, ask); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "applied"))
	if err != nil {
		t.Fatal(err)
	}
	attempts := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if calls != 1 || j.Completed != 1 || j.Cursor != "1" || j.Status != "done" || len(attempts) != 2 || attempts[0] != attempts[1] {
		t.Fatal(calls, j, attempts)
	}
}
