package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

func TestFinalWorkflowDecision(t *testing.T) {
	valid := `{"status":"done","message":"verified"}`
	for _, text := range []string{valid, "Results below\n```json\n" + valid + "\n```", "```\r\n" + valid + "\r\n```"} {
		var d result
		if err := decodeDecision(text, &d); err != nil || d.Status != "done" {
			t.Fatal(d, err)
		}
	}
	for _, text := range []string{"", valid + "\nI still need help", `{"status":"needs_input","message":" "}`, `{"status":"maybe"}`, "null"} {
		var d result
		if !errors.Is(decodeDecision(text, &d), errDecision) {
			t.Fatal("accepted", text)
		}
	}
}

func TestInvalidFinalMessageParksWithoutTryingToRepairOrPublishing(t *testing.T) {
	ctx := t.Context()
	cfg, forge := repairFixture(t, []string{"dev"}, 2)
	forge.tickets[1] = issues.Ticket{ID: 1, Title: "Decision", Body: "invalid-final-fixture", State: "opened", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, forge, db)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err = e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	overview, err := e.Overview(ctx)
	if err != nil || len(overview.Jobs) != 1 {
		t.Fatal(overview, err)
	}
	j := overview.Jobs[0]
	if j.Status != Blocked || j.Rounds != 0 || j.MR != 0 || len(j.Sessions) != 1 || !strings.Contains(j.Detail, "final message") || j.Detail != j.Sessions[0].Outcome {
		t.Fatal("invalid decision advanced or consumed a repair", j)
	}
}
