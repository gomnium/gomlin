package engine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

func findingFlowReply(prompt string) string {
	const blocked = `{"status":"needs_input","message":"Unexpected review fixture prompt"}`
	if strings.Contains(prompt, "Role: review") {
		mode := "focused"
		if strings.Contains(prompt, "Full review") {
			mode = "full"
		}
		log, err := os.OpenFile(".git/review-fixture-log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(6)
		}
		if _, err := log.WriteString(mode + "\n"); err != nil || log.Close() != nil {
			os.Exit(6)
		}
		switch {
		case strings.Contains(prompt, "Full review"):
			return `{"status":"done","message":"Two failures","findings":[{"id":"A","kind":"blocker","criterion":1,"description":"A fails"},{"id":"B","kind":"blocker","criterion":2,"description":"B fails"}]}`
		case !strings.Contains(prompt, "Focused review") || !strings.Contains(prompt, "git diff"):
			return blocked
		case strings.Contains(prompt, "A evidence") && strings.Contains(prompt, "B pending"):
			return `{"status":"changes","message":"B remains","checks":[{"id":"A","status":"resolved","evidence":"A passes"},{"id":"B","status":"open","evidence":"B still fails"}]}`
		case strings.Contains(prompt, "B evidence") && !strings.Contains(prompt, "A fails"):
			return `{"status":"done","message":"B verified","checks":[{"id":"B","status":"resolved","evidence":"B passes"}]}`
		case strings.Contains(prompt, "Additional acceptance criterion 4 from the operator") && !strings.Contains(prompt, "Operator declined"):
			if got, err := os.ReadFile("requested"); err != nil || string(got) != "implemented" {
				return blocked
			}
			return `{"status":"done","message":"Verified the operator request","findings":[{"id":"C","kind":"missed","criterion":3,"description":"C fails in the unchanged path"}]}`
		case strings.Contains(prompt, "Operator declined") && strings.Contains(prompt, "C fails"):
			return `{"status":"done","message":"Verified the delta","findings":[{"id":"C","kind":"missed","criterion":3,"description":"C fails in the unchanged path"},{"id":"D","kind":"follow_up","description":"Unrelated existing bug"}]}`
		default:
			return blocked
		}
	}
	if strings.Contains(prompt, "Additional acceptance criterion 4 from the operator") {
		if os.WriteFile("requested", []byte("implemented"), 0600) != nil {
			os.Exit(6)
		}
		return `{"status":"done","message":"implemented operator request"}`
	}
	if strings.Contains(prompt, "pipeline failed for") {
		if os.WriteFile("ci-fix", []byte("fixed"), 0600) != nil {
			os.Exit(6)
		}
		return `{"status":"done","message":"fixed CI"}`
	}
	if strings.Contains(prompt, "A fails") && strings.Contains(prompt, "B fails") {
		if strings.Contains(prompt, "omit-finding-responses") {
			return `{"status":"done","message":"repaired A"}`
		}
		if os.WriteFile("a", []byte("fixed"), 0600) != nil {
			os.Exit(6)
		}
		return `{"status":"done","message":"repaired A","responses":[{"id":"A","status":"fixed","evidence":"A evidence"},{"id":"B","status":"unresolved","evidence":"B pending"}]}`
	}
	if strings.Contains(prompt, "B fails") && !strings.Contains(prompt, "A fails") {
		if os.WriteFile("b", []byte("fixed"), 0600) != nil {
			os.Exit(6)
		}
		return `{"status":"done","message":"repaired B","responses":[{"id":"B","status":"fixed","evidence":"B evidence"}]}`
	}
	if !strings.Contains(prompt, "Open findings") && os.WriteFile("initial", []byte("candidate"), 0600) == nil {
		return `{"status":"done","message":"initial candidate"}`
	}
	return blocked
}

type reviewFlowForge struct {
	forgeFixture
	pipelines []string
	failNext  bool
}

func (f *reviewFlowForge) PipelineState(_ context.Context, _, _ int64, head string) (string, error) {
	f.pipelines = append(f.pipelines, head)
	if f.failNext {
		f.failNext = false
		return "failed", nil
	}
	return "success", nil
}

func TestFocusedReviewSurvivesRestart(t *testing.T) {
	testFocusedReviewWorkflow(t, false, false)
}

func TestChangedHeadAfterReviewDecisionRequiresFreshReview(t *testing.T) {
	testFocusedReviewWorkflow(t, true, false)
}

func TestMissingRepairResponsesInHistory(t *testing.T) {
	testFocusedReviewWorkflow(t, false, true)
}

func testFocusedReviewWorkflow(t *testing.T, changeHead, omitResponses bool) {
	t.Helper()
	ctx := t.Context()
	t.Setenv("GIT_AUTHOR_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_AUTHOR_EMAIL", "bot@example.test")
	t.Setenv("GIT_COMMITTER_EMAIL", "bot@example.test")
	repo := t.TempDir()
	for _, args := range [][]string{{"git", "init", "-b", "main"}, {"git", "commit", "--allow-empty", "-m", "start"}} {
		if _, err := command(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit := 3
	policy := config.Policy{Workflow: []string{"dev", "review", "ci"}, Roles: map[string]config.Role{
		"dev": {Kind: "developer", Agent: "test"}, "review": {Kind: "reviewer", Agent: "test"},
	}, Target: "main", Verify: "test -s a && test -s b", MaxTickets: 1, MaxRunners: 1, RepairLimit: &limit}
	cfg := config.Config{StateDir: t.TempDir(), MaxTickets: 1, MaxRunners: 1, Policy: policy, Profiles: map[string]config.Profile{
		"test": {Provider: "local", Command: []string{exe, "-test.run=^TestWorkflowAdapter$", "--", "fixture-adapter"}},
	}}
	f := &reviewFlowForge{forgeFixture: forgeFixture{project: issues.Project{ID: 5, Clone: repo, Branch: "main", Policy: policy},
		issue: issues.Ticket{ID: 83, Title: "finding-flow-fixture", Body: "## Acceptance criteria\n\n1. A passes.\n2. B passes.\n3. C passes.", State: "opened", Labels: []string{issues.Ready}}}}
	if omitResponses {
		f.issue.Title += " omit-finding-responses"
	}
	open := func() (*Engine, *model.Store) {
		t.Helper()
		db, err := model.Open(ctx, cfg.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		e, err := New(ctx, cfg, f, db)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return e, db
	}
	e, db := open()
	read := func() model.Run {
		t.Helper()
		rows, err := db.QueryRun().All(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("query runs: %+v %v", rows, err)
		}
		return rows[0]
	}
	step := func() model.Run {
		t.Helper()
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		return read()
	}
	step() // Initial development.
	first := step()
	firstRepair := step()
	if omitResponses {
		const failure = `missing response for finding "A"`
		if firstRepair.Status != Blocked || !strings.Contains(firstRepair.Detail, failure) {
			t.Fatalf("expected missing finding response to block repair: %+v", firstRepair)
		}
		overview, err := e.Overview(ctx)
		if err != nil || len(overview.Jobs) != 1 || len(overview.Jobs[0].Sessions) != 3 {
			t.Fatalf("expected three sessions in History: %+v (%v)", overview.Jobs, err)
		}
		repair := overview.Jobs[0].Sessions[2]
		if !strings.Contains(repair.Outcome, failure) || !strings.Contains(repair.RepairTrigger, "Two failures") {
			t.Fatalf("repair failure or trigger missing from History: %+v", repair)
		}
		return
	}
	partial := step()
	if first.Rounds != 1 || partial.Rounds != 2 || partial.Head == first.Head || partial.Status != Running {
		t.Fatalf("expected two repair rounds, got %s/%d and %s/%d", first.Status, first.Rounds, partial.Status, partial.Rounds)
	}
	assertReview := func(run model.Run, statuses map[string]string) reviewRecord {
		t.Helper()
		record, err := readReview(&run)
		got := make(map[string]string)
		for _, finding := range record.Findings {
			got[finding.ID] = finding.Status
		}
		if err != nil || record.Commit != run.Head || !reflect.DeepEqual(got, statuses) {
			t.Fatalf("review of %s: %+v, %v", run.Head, record, err)
		}
		return record
	}
	overview, err := e.Overview(ctx)
	if err != nil || len(overview.Jobs) != 1 || len(overview.Jobs[0].Sessions) != 4 {
		t.Fatalf("expected four sessions in History: %+v (%v)", overview.Jobs, err)
	}
	sessions := overview.Jobs[0].Sessions
	if review := sessions[1]; review.Outcome != "Changes requested" || review.Decision != "changes" || review.Message != "Two failures" {
		t.Fatalf("review decision missing from History: %+v", review)
	}
	if repair := sessions[2]; !strings.Contains(repair.RepairTrigger, "Two failures") || repair.Message != "repaired A" {
		t.Fatalf("repair trigger missing from History: %+v", repair)
	}
	assertReview(first, map[string]string{"A": "open", "B": "open"})
	partialReview := assertReview(partial, map[string]string{"A": "resolved", "B": "open"})
	db.Close()
	e, db = open()
	reloaded := read()
	if got := assertReview(reloaded, map[string]string{"A": "resolved", "B": "open"}); !reflect.DeepEqual(got, partialReview) || reloaded.Rounds != 2 {
		t.Fatalf("lost review checkpoint after restart: %+v", got)
	}
	step() // Second repair sees only B.
	ci := step()
	if ci.Position != 2 || ci.Head == partial.Head || ci.Rounds != 2 {
		t.Fatalf("expected CI for the repaired candidate: %+v", ci)
	}
	assertReview(ci, map[string]string{"A": "resolved", "B": "resolved"})
	if len(f.pipelines) != 0 {
		t.Fatalf("ran CI before the blockers were resolved: %v", f.pipelines)
	}
	step()
	ready := step()
	if ready.Status != Ready || len(f.pipelines) == 0 || f.pipelines[0] != ci.Head {
		t.Fatalf("expected merge readiness after CI for %s: %+v, pipelines %v", ci.Head, ready, f.pipelines)
	}
	base, err := command(ctx, repo, "git", "rev-parse", "main")
	if err != nil || ready.VerifiedTarget == nil || *ready.VerifiedTarget != base || ready.Base != ci.Head {
		t.Fatalf("verified the wrong candidate/base pair: %s/%v, want %s/%s (%v)", ready.Base, ready.VerifiedTarget, ci.Head, base, err)
	}
	f.Comment(ctx, 5, 83, "Write the requested file")
	f.Labels(ctx, 5, 83, issues.Changes, nil)
	step() // Developer implements operator feedback.
	waiting := step()
	if waiting.Status != Waiting || waiting.Rounds != 2 || !strings.Contains(f.note.Body, "approve C or decline C") {
		t.Fatalf("expected an operator decision before another repair: %+v", waiting)
	}
	assertReview(waiting, map[string]string{"A": "resolved", "B": "resolved", "C": "pending"})
	db.Close()
	e, db = open()
	if changeHead {
		for _, args := range [][]string{{"git", "switch", ticketBranch(waiting)}, {"git", "commit", "--allow-empty", "-m", "remote edit while waiting"}, {"git", "switch", "main"}} {
			if _, err := command(ctx, repo, args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.Comment(ctx, 5, 83, "decline C")
	f.Labels(ctx, 5, 83, issues.Continue, nil)
	resumed := step()
	if changeHead {
		if resumed.Head == waiting.Head || resumed.Position != 1 || !f.mr.Draft {
			t.Fatalf("expected the replacement candidate to await review in Draft: %+v", resumed)
		}
		reviewed := step()
		assertReview(reviewed, map[string]string{"A": "resolved", "B": "resolved", "C": "declined", "D": "recorded"})
		if reviewed.Position != 2 || reviewed.Rounds != 2 || !f.mr.Draft {
			t.Fatalf("fresh review must precede CI and promotion: %+v", reviewed)
		}
		step()
		if promoted := step(); promoted.Status != Ready || f.mr.Draft {
			t.Fatalf("freshly reviewed candidate did not become Ready: %+v", promoted)
		}
		return
	}
	record := assertReview(resumed, map[string]string{"A": "resolved", "B": "resolved", "C": "declined"})
	if resumed.Position != 2 || resumed.Rounds != 2 || record.Findings[2].Decision != "decline" {
		t.Fatalf("decline did not send the candidate to CI: %+v, %+v", resumed, record)
	}

	newTarget, err := command(ctx, repo, "git", "commit", "--allow-empty", "-m", "advance target")
	if err != nil {
		t.Fatal(newTarget, err)
	}
	updated := step()
	if updated.Position != 1 || updated.Head == resumed.Head {
		t.Fatalf("updated target did not schedule review of a new candidate: %+v", updated)
	}
	targetReviewed := step()
	assertReview(targetReviewed, map[string]string{"A": "resolved", "B": "resolved", "C": "declined", "D": "recorded"})
	if targetReviewed.Position != 2 || targetReviewed.Rounds != 2 || targetReviewed.Status != Running {
		t.Fatalf("rediscovery and follow-up should leave routing unchanged: %+v", targetReviewed)
	}
	f.failNext = true
	if repair := step(); repair.Position != 0 || repair.Rounds != 3 || repair.Status != Running {
		t.Fatalf("CI failure did not request a repair: %+v", repair)
	}
	step()
	repaired := step()
	assertReview(repaired, map[string]string{"A": "resolved", "B": "resolved", "C": "declined", "D": "recorded"})
	if repaired.Position != 2 || repaired.Head == targetReviewed.Head {
		t.Fatalf("CI repair did not receive focused review: %+v", repaired)
	}
	step()
	ready = step()
	base, err = command(ctx, repo, "git", "rev-parse", "main")
	if err != nil || ready.Status != Ready || ready.VerifiedTarget == nil || *ready.VerifiedTarget != base || ready.Base != repaired.Head {
		t.Fatalf("expected a fresh candidate/base verification after the target advance and CI repair: %+v (%v)", ready, err)
	}
	modes, err := os.ReadFile(filepath.Join(e.workspace(&ready), ".git", "review-fixture-log"))
	if err != nil || string(modes) != "full\n"+strings.Repeat("focused\n", 5) {
		t.Fatalf("expected exactly one full review and five focused reviews, got %q (%v)", modes, err)
	}
}
