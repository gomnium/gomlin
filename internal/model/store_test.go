package model

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenMigratesLegacyRunWithoutChangingWorkflowState(t *testing.T) {
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state #1 100%")
	db, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := Run{TicketKey: "5/83", ProjectID: 5, IssueID: 83, Position: 1, Rounds: 2,
		Status: "blocked", Feedback: "legacy review feedback", Usage: `[{"Role":"review"}]`, Head: "candidate"}
	if err = legacy.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"ALTER TABLE runs DROP COLUMN review", "ALTER TABLE runs DROP COLUMN verified_target"} {
		if _, err = db.pool.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "runs.db")); err != nil || info.Size() == 0 {
		t.Fatalf("database missing at configured path: %v, %v", info, err)
	}
	db, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryRun().All(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("query runs: %+v %v", rows, err)
	}
	got := rows[0]
	if got.Review != nil || got.VerifiedTarget != nil || got.Status != legacy.Status ||
		got.Rounds != legacy.Rounds || got.Position != legacy.Position || got.Feedback != legacy.Feedback ||
		got.Usage != legacy.Usage || got.Head != legacy.Head {
		t.Fatalf("migration changed the saved run: %+v", got)
	}
}
