package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/planner"
)

func TestDeclinedFindingStaysDeclinedUntilRegression(t *testing.T) {
	finding := reviewFinding{ID: "C", Kind: "missed", Criterion: 1, Description: "C fails"}
	review := reviewRecord{Commit: "initial"}
	if err := review.complete("discovered", 1, result{Status: "done", Findings: []reviewFinding{finding}}); err != nil {
		t.Fatal(err)
	}
	if !review.answer("decline C") {
		t.Fatal("could not decline C")
	}
	if err := review.complete("unchanged-failure", 1, result{Status: "done", Findings: []reviewFinding{finding}}); err != nil {
		t.Fatal(err)
	}
	if review.pending() != "" || len(review.open()) != 0 || review.Findings[0].Status != "declined" {
		t.Fatalf("unchanged failure lost its decline: %+v", review)
	}
	if err := review.complete("fixed", 1, result{Status: "done"}); err != nil {
		t.Fatal(err)
	}
	var run model.Run
	review.save(&run)
	review, err := readReview(&run)
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = "blocker"
	finding.Regression = "The check passed at fixed and fails after the current diff removes the validation."
	if err := review.complete("regressed", 1, result{Status: "changes", Findings: []reviewFinding{finding}}); err != nil {
		t.Fatal(err)
	}
	open := review.open()
	if review.Commit != "regressed" || review.pending() != "" || len(open) != 1 || open[0].ID != "C" || open[0].Decision != "decline" || open[0].Regression != finding.Regression {
		t.Fatalf("expected the recurring regression to reopen C and preserve the earlier decision: %+v", review)
	}
}

type reviewLoginForge struct {
	*familyForge
	readsUntilExpiry int
}

func (f *reviewLoginForge) GetMR(ctx context.Context, pid, id int64) (issues.MR, error) {
	if f.readsUntilExpiry > 0 {
		f.readsUntilExpiry--
		if f.readsUntilExpiry == 0 {
			return issues.MR{}, loginFailure{}
		}
	}
	return f.familyForge.GetMR(ctx, pid, id)
}

func TestReviewerCitationCorrection(t *testing.T) {
	for _, tc := range []struct {
		mode, status, findingStatus string
		position, rounds            int
	}{
		{"correction-follow-up", Running, "recorded", 2, 0},
		{"correction-blocker", Running, "open", 0, 1},
		{"invalid-correction", Blocked, "", 1, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := t.Context()
			cfg, forge := repairFixture(t, []string{"dev", "review", "ci"}, 2)
			cfg.Policy.Roles["review"] = config.Role{Kind: "reviewer", Agent: "test"}
			forge.tickets[1] = issues.Ticket{ID: 1, Title: "legacy-review-fixture " + tc.mode, Body: "answer-fixture", State: "opened", Labels: []string{issues.Ready}}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			login := &reviewLoginForge{familyForge: forge}
			e, err := New(ctx, cfg, login, db)
			if err != nil {
				t.Fatal(err)
			}
			step := func() model.Run {
				t.Helper()
				if err := e.cycle(ctx); err != nil {
					t.Fatal(err)
				}
				e.Wait()
				rows, err := db.QueryRun().All(ctx)
				if err != nil || len(rows) != 1 {
					t.Fatalf("query runs: %+v (%v)", rows, err)
				}
				return rows[0]
			}
			initial := step()
			if tc.mode == "invalid-correction" {
				if err := os.WriteFile(filepath.Join(e.workspace(&initial), ".git", "invalid-review-correction"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := step()
			state, err := e.Overview(ctx)
			if err != nil || len(state.Jobs) != 1 || len(state.Jobs[0].Sessions) != 2 || state.Jobs[0].Sessions[1].Role != "review" {
				t.Fatalf("expected one developer and one reviewer session: %+v (%v)", state, err)
			}
			if run.Status != tc.status || run.Head != initial.Head || run.Position != tc.position || run.Rounds != tc.rounds {
				t.Fatalf("unexpected review routing: %+v", run)
			}
			record, err := readReview(&run)
			if err != nil {
				t.Fatal(err)
			}
			if tc.findingStatus != "" {
				if record.Commit != initial.Head || len(record.Findings) != 1 || record.Findings[0].Status != tc.findingStatus || record.Findings[0].Regression != "Check passed before the delta and now exits 1" {
					t.Fatalf("correction lost the candidate or finding: %+v", record)
				}
				return
			}
			if !strings.Contains(run.Detail, "correction must preserve the findings and checks") || record.Commit != "" {
				t.Fatalf("expected invalid correction to leave checkpoint untouched: %+v", run)
			}
			if !state.Jobs[0].CanRetryReview {
				t.Fatal("invalid correction did not offer a retry")
			}
			stateBeforeRetry := state.Jobs[0].Sessions
			// Reproduce the persisted detail from before citation correction existed.
			run.Detail = `Agent reply had no valid workflow decision: finding "A" cites unknown criterion 999`
			run.Rounds = 1
			record.Commit = initial.Head
			record.Findings = []reviewFinding{{ID: "previous", Kind: "suggestion", Status: "recorded"}}
			record.save(&run)
			if err := run.Update(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			mr := forge.requests[int64(run.MergeRequest)]
			// The provider fixture reads the candidate from the remote ref.
			ref := "refs/heads/" + mr.Source
			if _, err := command(ctx, forge.project.Clone, "git", "update-ref", ref, "refs/heads/main", run.Head); err != nil {
				t.Fatal(err)
			}
			if err := e.RetryReview(ctx, run.ID); err == nil || !strings.Contains(err.Error(), "merge request") {
				t.Fatalf("retry accepted a different published head: %v", err)
			}
			if blocked := step(); blocked.Status != Blocked || blocked.Head != run.Head || blocked.Usage != run.Usage {
				t.Fatalf("candidate rejection modified the blocked run: %+v", blocked)
			}
			if _, err := command(ctx, forge.project.Clone, "git", "update-ref", ref, run.Head); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(e.workspace(&run), ".git", "retry-review-fixture"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := e.RetryReview(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			rows, err := db.QueryRun().All(ctx)
			if err != nil || len(rows) != 1 || rows[0].Status != Queued || rows[0].Usage != run.Usage || !reflect.DeepEqual(rows[0].Review, run.Review) {
				t.Fatalf("queueing retry altered review checkpoint or history: %+v (%v)", rows, err)
			}
			// Let reconciliation read the MR first, then fail the worker confirmation.
			login.readsUntilExpiry = 2
			held := step()
			if held.Status != Auth || !strings.Contains(held.Detail, "provider session expired") ||
				held.Position != run.Position || held.Head != run.Head || held.Rounds != run.Rounds ||
				held.Usage != run.Usage || !reflect.DeepEqual(held.Review, run.Review) {
				t.Fatalf("expired login did not preserve the review retry: %+v", held)
			}
			retried := step()
			if retried.Status != Running || retried.Position != 2 || retried.Head != run.Head || retried.Rounds != run.Rounds {
				t.Fatalf("retry did not review the same candidate directly: %+v", retried)
			}
			state, err = e.Overview(ctx)
			if err != nil || len(state.Jobs[0].Sessions) != 3 || state.Jobs[0].Sessions[2].Role != "review" || !reflect.DeepEqual(state.Jobs[0].Sessions[:2], stateBeforeRetry) {
				t.Fatalf("retry did not append only a reviewer session: %+v (%v)", state, err)
			}
			saved, err := readReview(&retried)
			if err != nil || saved.Commit != run.Head || saved.Summary != "Retried review" || !reflect.DeepEqual(saved.Findings, record.Findings) {
				t.Fatalf("retry did not retain the previous finding: %+v (%v)", saved, err)
			}
		})
	}
}

func TestReviewerFindingCorrection(t *testing.T) {
	for _, name := range []string{"valid-duplicate", "invalid-duplicate", "invalid-check-corrected", "invalid-check-rejected", "legacy-invalid-check"} {
		rejected := name == "invalid-duplicate" || name == "invalid-check-rejected"
		legacy := name == "legacy-invalid-check"
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			cfg, forge := repairFixture(t, []string{"dev", "review", "ci"}, 2)
			cfg.Policy.Roles["review"] = config.Role{Kind: "reviewer", Agent: "test"}
			forge.tickets[87] = issues.Ticket{ID: 87, Title: "duplicate-review-fixture " + name, Body: "answer-fixture\n\n## Acceptance criteria\n1. Save the report\nincluding its checksum.\n\n\t~~~text\n\tChecksum example\n\t~~~", State: "opened", Labels: []string{issues.Ready}}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			e, err := New(ctx, cfg, forge, db)
			if err != nil {
				t.Fatal(err)
			}
			step := func() model.Run {
				t.Helper()
				if err := e.cycle(ctx); err != nil {
					t.Fatal(err)
				}
				e.Wait()
				rows, err := db.QueryRun().All(ctx)
				if err != nil || len(rows) != 1 {
					t.Fatalf("query runs: %+v (%v)", rows, err)
				}
				return rows[0]
			}
			initial := step()
			finding := reviewFinding{ID: "complete-criterion-text", Kind: "blocker", Criterion: 1, Description: "Checksum missing", Status: "open"}
			record := reviewRecord{Commit: initial.Head, Findings: []reviewFinding{finding}}
			run := initial
			run.Rounds = 1
			record.save(&run)
			if legacy {
				run.Status = Blocked
				run.Detail = `Agent reply had no valid workflow decision: invalid or repeated response for finding "complete-criterion-text"`
			}
			if err := run.Update(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			checkpoint := run.Review
			if !legacy {
				run = step()
			}
			if rejected || legacy {
				reason := "saved status: open"
				if name == "invalid-check-rejected" {
					reason = `response for finding "complete-criterion-text": missing evidence`
				}
				if rejected && (run.Status != Blocked || !strings.HasPrefix(run.Detail, rejectedCorrection) ||
					!strings.Contains(run.Detail, reason) || !reflect.DeepEqual(run.Review, checkpoint)) {
					t.Fatalf("invalid correction changed the checkpoint or failed to block: %+v", run)
				}
				if name == "invalid-duplicate" {
					run.Detail = `Agent reply had no valid workflow decision: finding "complete-criterion-text" already exists`
					if err := run.Update(ctx, db.Client); err != nil {
						t.Fatal(err)
					}
				}
				state, err := e.Overview(ctx)
				if err != nil || len(state.Jobs) != 1 || !state.Jobs[0].CanRetryReview {
					t.Fatalf("blocked review did not offer a retry: %+v (%v)", state, err)
				}
				if err := os.WriteFile(filepath.Join(e.workspace(&run), ".git", "retry-review-fixture"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				if err := e.RetryReview(ctx, run.ID); err != nil {
					t.Fatal(err)
				}
				queued, err := db.QueryRun().All(ctx)
				if err != nil || len(queued) != 1 || !reflect.DeepEqual(queued[0].Review, checkpoint) || queued[0].Rounds != 1 {
					t.Fatalf("retry changed saved review or repair count: %+v (%v)", queued, err)
				}
				run = step()
			}
			saved, err := readReview(&run)
			finding.Status, finding.Evidence = "resolved", "The report includes its checksum."
			if err != nil || run.Head != initial.Head || run.Rounds != 1 || run.Position != 2 || saved.Commit != initial.Head || !reflect.DeepEqual(saved.Findings, []reviewFinding{finding}) {
				t.Fatalf("expected the same candidate and corrected finding without repair: %+v (%v)", saved, err)
			}
			state, err := e.Overview(ctx)
			want := 2
			if rejected {
				want = 3
			}
			if err != nil || len(state.Jobs[0].Sessions) != want || state.Jobs[0].Sessions[want-1].Role != "review" || state.Jobs[0].Sessions[1].Role != "review" {
				t.Fatalf("unexpected session history: %+v (%v)", state, err)
			}
		})
	}
}

func TestInvalidFindingCorrectionPreservesValidCheck(t *testing.T) {
	for _, changeValidCheck := range []bool{true, false} {
		name := "preserve-check"
		if changeValidCheck {
			name = "change-check"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			cfg, forge := repairFixture(t, []string{"dev", "review", "ci"}, 2)
			cfg.Policy.Roles["review"] = config.Role{Kind: "reviewer", Agent: "test"}
			forge.tickets[87] = issues.Ticket{ID: 87, Title: "mixed-review-fixture " + name, Body: "answer-fixture", State: "opened", Labels: []string{issues.Ready}}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			e, err := New(ctx, cfg, forge, db)
			if err != nil {
				t.Fatal(err)
			}
			step := func() model.Run {
				t.Helper()
				if err := e.cycle(ctx); err != nil {
					t.Fatal(err)
				}
				e.Wait()
				rows, err := db.QueryRun().All(ctx)
				if err != nil || len(rows) != 1 {
					t.Fatalf("query runs: %+v (%v)", rows, err)
				}
				return rows[0]
			}
			run := step()
			record := reviewRecord{Commit: run.Head, Findings: []reviewFinding{
				{ID: "A", Kind: "blocker", Status: "open", Description: "A fails"},
				{ID: "B", Kind: "blocker", Status: "open", Description: "B fails"},
			}}
			record.save(&run)
			if err := run.Update(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			checkpoint := run.Review
			run = step()
			if changeValidCheck {
				if run.Status != Blocked || !strings.HasPrefix(run.Detail, rejectedCorrection) ||
					!strings.Contains(run.Detail, `finding "B": missing evidence`) || !reflect.DeepEqual(run.Review, checkpoint) {
					t.Fatalf("expected the altered check to block without changing the checkpoint: %+v", run)
				}
				return
			}
			saved, err := readReview(&run)
			record.Findings[0].Evidence = "A still fails"
			record.Findings[1].Status, record.Findings[1].Evidence = "resolved", "B passes"
			if err != nil || run.Status != Running || run.Position != 0 || run.Rounds != 1 ||
				!reflect.DeepEqual(saved.Findings, record.Findings) {
				t.Fatalf("expected developer repair for A with B resolved: %+v, review %+v (%v)", run, saved, err)
			}
		})
	}
}

func TestDuplicateFindingCorrectionPreservesExistingCheck(t *testing.T) {
	finding := reviewFinding{ID: "complete-criterion-text", Status: "open"}
	review := reviewRecord{Findings: []reviewFinding{finding}}
	check := findingResponse{ID: finding.ID, Status: "open", Evidence: "The checksum is missing."}
	original := result{Status: "changes", Findings: []reviewFinding{finding}, Checks: []findingResponse{check}}
	corrected := result{Status: "changes", Checks: []findingResponse{check}}
	if err := review.validateCorrection("candidate", original, corrected, false); err != nil {
		t.Fatal(err)
	}
	corrected.Status = "done"
	corrected.Checks[0].Status = "resolved"
	corrected.Checks[0].Evidence = "The checksum is present."
	if err := review.validateCorrection("candidate", original, corrected, false); !errors.Is(err, errDecision) {
		t.Fatalf("expected correction to reject a changed check, got %v", err)
	}
}

func TestResolvedFindingRequiresRegressionToReopen(t *testing.T) {
	saved := reviewFinding{ID: "complete-criterion-text", Kind: "blocker", Criterion: 1, Description: "Checksum missing", Status: "resolved", Evidence: "Checksum reported"}
	original := result{Status: "changes", Findings: []reviewFinding{{
		ID: saved.ID, Kind: saved.Kind, Criterion: saved.Criterion, Description: saved.Description,
	}}}
	review := reviewRecord{Commit: "resolved", Findings: []reviewFinding{saved}}
	var conflict existingFinding
	if err := review.complete("candidate", 1, original); !errors.As(err, &conflict) || conflict.status != "resolved" {
		t.Fatalf("expected a resolved conflict: %v", err)
	}
	keep := result{Status: "done"}
	if err := review.validateCorrection("candidate", original, keep, false); err != nil {
		t.Fatal(err)
	}
	if err := review.complete("candidate", 1, keep); err != nil || !reflect.DeepEqual(review.Findings, []reviewFinding{saved}) {
		t.Fatalf("correction lost the saved resolution: %+v (%v)", review, err)
	}
	reopen := original
	reopen.Findings = []reviewFinding{original.Findings[0]}
	reopen.Findings[0].Regression = "The previous commit reports a checksum. The current output ends before the checksum."
	if err := review.validateCorrection("regressed", original, reopen, false); err != nil {
		t.Fatal(err)
	}
	if err := review.complete("candidate", 1, reopen); !errors.As(err, &conflict) {
		t.Fatalf("the same candidate reopened a resolved finding: %v", err)
	}
	if err := review.validateCorrection("candidate", reopen, keep, false); err != nil {
		t.Fatalf("expected correction to retain the same-commit resolution: %v", err)
	}
	if err := review.complete("candidate", 1, keep); err != nil || !reflect.DeepEqual(review.Findings, []reviewFinding{saved}) {
		t.Fatalf("correction lost the saved resolution: %+v (%v)", review, err)
	}
	if err := review.validateCorrection("regressed", reopen, keep, false); !errors.Is(err, errDecision) {
		t.Fatalf("expected correction to preserve regression evidence on a new candidate, got %v", err)
	}
	if err := review.complete("regressed", 1, reopen); err != nil || len(review.open()) != 1 {
		t.Fatalf("expected the evidenced regression to reopen the finding: %+v (%v)", review, err)
	}
}

func TestReviewPromptsListAcceptedCriteria(t *testing.T) {
	criteria := planner.CriterionTexts("## Acceptance criteria\n\n1. Keep the original result.\nVerify its checksum.\n\n   ```text\n   1. Sample output\n     indented output\n   ```\n\n   ```makefile\n   build:\n   \tgo build\n   ```\n\n\t~~~text\n\tTabbed example\n\t~~~\n2) Save the new result.\n\n## Notes\n1. Ignore this list.")
	for _, commit := range []string{"", "previous"} {
		review := reviewRecord{Commit: commit, OperatorChange: "Show both results."}
		prompt := review.prompt("reviewer", "candidate", "base", criteria)
		for _, expected := range []string{"1. Keep the original result.\nVerify its checksum.\n\n```text\n1. Sample output\n  indented output\n```\n\n```makefile\nbuild:\n\tgo build\n```\n\n ~~~text\n Tabbed example\n ~~~", "2. Save the new result.", "3. Show both results. (operator-added, unavailable for missed findings)"} {
			if !strings.Contains(prompt, expected) || strings.Contains(prompt, "Ignore this list") {
				t.Fatalf("unexpected criteria for review from %q: %s", commit, prompt)
			}
		}
	}
	legacy := (reviewRecord{}).prompt("reviewer", "candidate", "base", nil)
	if !strings.Contains(legacy, "omit the criterion field") || !strings.Contains(legacy, "observable evidence") {
		t.Fatal(legacy)
	}
}

func TestLegacyReviewValidatesCriterion(t *testing.T) {
	for _, tc := range []struct {
		name, operatorChange string
		criterion            int
		valid                bool
	}{
		{name: "unknown", criterion: 999},
		{name: "no operator criterion", criterion: 1},
		{name: "operator criterion", operatorChange: "Make the check pass", criterion: 1, valid: true},
		{name: "beyond operator criterion", operatorChange: "Make the check pass", criterion: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			review := reviewRecord{LegacyFeedback: "Earlier review", OperatorChange: tc.operatorChange}
			finding := reviewFinding{ID: "A", Kind: "blocker", Criterion: tc.criterion, Description: "Check fails"}
			err := review.complete("candidate", 0, result{Status: "changes", Findings: []reviewFinding{finding}})
			if tc.valid {
				if err != nil || len(review.open()) != 1 || review.Commit != "candidate" {
					t.Fatalf("expected operator criterion to open a blocker: %+v (%v)", review, err)
				}
			} else if !errors.Is(err, errDecision) || review.Commit != "" || len(review.Findings) != 0 {
				t.Fatalf("invalid citation must fail before recording a checkpoint or routing repair: %+v (%v)", review, err)
			}
		})
	}
}

func TestInvalidReviewCheckReasons(t *testing.T) {
	valid := findingResponse{ID: "saved", Status: "resolved", Evidence: "Observed pass"}
	for _, tc := range []struct {
		reason string
		checks []findingResponse
	}{
		{"duplicate check", []findingResponse{valid, valid}},
		{"ID not open", []findingResponse{{ID: "unknown", Status: "resolved", Evidence: "Observed pass"}}},
		{"invalid status", []findingResponse{{ID: "saved", Status: "fixed", Evidence: "Observed pass"}}},
		{"missing evidence", []findingResponse{{ID: "saved", Status: "resolved", Evidence: " "}}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			review := reviewRecord{Findings: []reviewFinding{{ID: "saved", Status: "open"}}}
			err := review.complete("candidate", 0, result{Status: "done", Checks: tc.checks})
			if !errors.Is(err, errDecision) || !strings.Contains(err.Error(), tc.reason) ||
				!strings.Contains(err.Error(), `"`+tc.checks[len(tc.checks)-1].ID+`"`) {
				t.Fatalf("expected reason %q and finding ID, got %v", tc.reason, err)
			}
		})
	}
}
