package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/model/ent"
	"github.com/gomnium/gomlin/internal/pricing"
)

type failedPipelineForge struct{ *familyForge }

func (f failedPipelineForge) PipelineState(ctx context.Context, pid int64, mr int64, head string) (string, error) {
	candidate, err := f.GetMR(ctx, pid, mr)
	if err != nil {
		return "", err
	}
	if head == "" || candidate.Head != head {
		return "", errors.New("wrong candidate SHA")
	}
	if candidate.Source == "gomlin/issue-1" {
		return "", errors.New("candidate CI failed: payments test")
	}
	return "success", nil
}

func repairFixture(t *testing.T, workflow []string, budget int) (config.Config, *familyForge) {
	t.Helper()
	repo := t.TempDir()
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(key, "Fixture")
	}
	for _, key := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "fixture@example.invalid")
	}
	for _, args := range [][]string{{"git", "init", "-b", "main"}, {"git", "commit", "--allow-empty", "-m", "fixture"}} {
		if _, err := command(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	policy := config.Policy{
		Workflow: workflow, Roles: map[string]config.Role{"dev": {Kind: "developer", Agent: "test"}},
		Target: "main", Verify: "test -s result.txt", MaxTickets: 1, MaxRunners: 1, RepairLimit: &budget,
	}
	cfg := config.Config{
		StateDir: t.TempDir(), MaxTickets: 1, MaxRunners: 1, Policy: policy,
		Profiles: map[string]config.Profile{"test": {Provider: "local", Command: []string{exe, "-test.run=^TestWorkflowAdapter$", "--", "fixture-adapter"}}},
	}
	project := issues.Project{ID: 5, Name: "g/p", Clone: repo, Branch: "main", Policy: policy}
	return cfg, &familyForge{
		forgeFixture: forgeFixture{project: project},
		tickets:      map[int64]issues.Ticket{}, requests: map[int64]issues.MR{},
	}
}

func TestCIRepairReachesDeveloperAndBlockedTicketReleasesCapacity(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev", "ci"}, 1)
	f := failedPipelineForge{base}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	runUntil := func(id int, want string) Overview {
		t.Helper()
		for range 10 {
			if err := e.cycle(ctx); err != nil {
				t.Fatal(err)
			}
			e.Wait()
			v, err := e.Overview(ctx)
			if err != nil || v.Error != "" {
				t.Fatalf("overview %+v, %v", v, err)
			}
			for _, j := range v.Jobs {
				if j.Issue == id && j.Status == want {
					return v
				}
			}
		}
		t.Fatalf("ticket %d never reached %s", id, want)
		return Overview{}
	}
	add := func(id int64) {
		f.tickets[id] = issues.Ticket{ID: id, State: "opened", Title: fmt.Sprint("Task ", id), Body: "answer-fixture", Labels: []string{issues.Ready}}
	}
	add(1)
	v := runUntil(1, Blocked)
	if !f.requests[int64(v.Jobs[0].MR)].Draft || v.ReservedRunners != 0 || v.Jobs[0].Rounds != 1 || len(v.Jobs[0].Sessions) != 2 || !slices.Contains(f.tickets[1].Labels, issues.Blocked) {
		t.Fatalf("budget/capacity: %+v", v)
	}
	first, repair := v.Jobs[0].Sessions[0], v.Jobs[0].Sessions[1]
	if first.Decision != "done" || first.RepairTrigger != "" || !strings.Contains(repair.RepairTrigger, "candidate CI failed: payments test") {
		t.Fatalf("saved decisions and repair trigger: %+v %+v", first, repair)
	}
	content, err := os.ReadFile(filepath.Join(e.workspace(&model.Run{ProjectID: 5, IssueID: 1}), "result.txt"))
	if err != nil || !strings.Contains(string(content), "candidate CI failed: payments test") {
		t.Fatalf("developer did not receive failing CI details: %s %v", content, err)
	}
	add(2)
	v = runUntil(2, Ready)
	if len(v.Jobs) != 2 || v.ReservedRunners != 0 || len(f.merges) != 0 {
		t.Fatalf("unrelated ticket: %+v", v)
	}
	second := v.Jobs[0]
	mr := f.requests[int64(second.MR)]
	mr.State = "merged"
	mr.Head = "different-head"
	f.requests[mr.ID] = mr
	if err = e.cycle(ctx); err != nil {
		t.Fatal(err)
	}
	v, err = e.Overview(ctx)
	if err != nil || v.Jobs[0].Status != Merged {
		t.Fatalf("external merge was not recorded: %+v %v", v, err)
	}
}

func TestShutdownSavesCancelledRepairSession(t *testing.T) {
	ctx := t.Context()
	cfg, forge := repairFixture(t, []string{"ci", "dev"}, 2)
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, forge, db)
	if err != nil {
		t.Fatal(err)
	}
	e.prices = nil // The fixture uses only local services.
	ticket := issues.Ticket{ID: 1, Body: "closing-turn-fixture"}
	policy, err := json.Marshal(Snapshot{
		Ticket: ticket, Policy: cfg.Policy, Profiles: cfg.Profiles, Repo: forge.project.Clone,
	})
	if err != nil {
		t.Fatal(err)
	}
	const trigger = "candidate CI failed: payments test"
	run := model.Run{
		TicketKey: "5/1", ProjectID: 5, IssueID: 1, Policy: string(policy),
		Status: Running, Position: 1, Rounds: 1, RepairTrigger: trigger,
	}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}

	turnCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	finished := make(chan error, 1)
	go func() {
		defer close(finished)
		e.turn.Lock()
		defer e.turn.Unlock()
		finished <- e.step(turnCtx, &run)
	}()
	defer func() {
		cancel()
		<-finished
	}()
	started := filepath.Join(e.workspace(&model.Run{ProjectID: 5, IssueID: 1}), "turn-started")
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case <-turnCtx.Done():
			t.Fatal(turnCtx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	err = <-finished
	if err != context.Canceled {
		t.Fatalf("step returned %v", err)
	}
	saved, err := db.Client.Run.Get(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []pricing.Entry
	if saved.Usage != "" {
		if err := json.Unmarshal([]byte(saved.Usage), &sessions); err != nil {
			t.Fatal(err)
		}
	}
	if len(sessions) != 1 || sessions[0].SessionID != "s" || sessions[0].RepairTrigger != trigger ||
		!strings.Contains(sessions[0].Outcome, context.Canceled.Error()) {
		t.Fatalf("saved sessions = %+v", sessions)
	}
	if saved.Status != Running || saved.Position != 1 || saved.Rounds != 1 || saved.RepairTrigger != "" {
		t.Fatalf("saved workflow state = %+v", saved)
	}
}

func TestShutdownDuringRepairRoutingRetainsReviewerPosition(t *testing.T) {
	ctx := t.Context()
	cfg, forge := repairFixture(t, []string{"dev", "review"}, 2)
	cfg.Policy.Roles["review"] = config.Role{Kind: "reviewer", Agent: "test"}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, forge, db)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := json.Marshal(Snapshot{
		Ticket: issues.Ticket{ID: 1, Body: "answer-fixture structured-review-changes\n\n## Acceptance criteria\n\n1. Check passes."},
		Policy: cfg.Policy, Profiles: cfg.Profiles, Repo: forge.project.Clone,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := model.Run{
		TicketKey: "5/1", ProjectID: 5, IssueID: 1, Policy: string(policy),
		Status: Running,
	}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}

	e.turn.Lock()
	err = e.step(ctx, &run)
	e.turn.Unlock()
	if err != nil || run.Position != 1 || run.Head == "" {
		t.Fatalf("prepare candidate for review: position %d, head %q, error %v", run.Position, run.Head, err)
	}

	stepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	routingCancelled := false
	db.Client.Run.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if rounds, ok := m.(*ent.RunMutation).Rounds(); ok && rounds == 1 {
				routingCancelled = true
				cancel()
				return nil, ctx.Err()
			}
			return next.Mutate(ctx, m)
		})
	})
	e.turn.Lock()
	err = e.step(stepCtx, &run)
	e.turn.Unlock()
	if !routingCancelled || !errors.Is(err, context.Canceled) {
		t.Fatalf("routing cancelled = %t, step error = %v", routingCancelled, err)
	}

	saved, err := db.Client.Run.Get(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []pricing.Entry
	if err := json.Unmarshal([]byte(saved.Usage), &sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[1].Decision != "changes" ||
		sessions[1].Message != "The candidate needs repair" || sessions[1].RepairTrigger != "" {
		t.Fatalf("saved sessions = %+v", sessions)
	}
	if saved.Status != Running || saved.Position != 1 || saved.Rounds != 0 || saved.RepairTrigger != "" {
		t.Fatalf("saved workflow state = %+v", saved)
	}
}

func TestChangeRequestRequiresFreshOperatorCommentAndResetsBlockedBudget(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := model.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &forgeFixture{project: issues.Project{ID: 5, Name: "g/p"}, issue: issues.Ticket{ID: 1, State: "opened", Labels: []string{issues.Changes}}}
	e, err := New(ctx, config.Config{StateDir: dir}, f, db)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := json.Marshal(Snapshot{Policy: config.Policy{Workflow: []string{"plan", "dev", "review"}, Roles: map[string]config.Role{"dev": {Kind: "developer"}}}})
	if err != nil {
		t.Fatal(err)
	}
	r := model.Run{TicketKey: "5/1", ProjectID: 5, IssueID: 1, Status: Blocked, Rounds: 2, Position: 2, NoteCursor: 6, Policy: string(snap)}
	if err = r.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	for _, n := range []issues.Note{{ID: 6, Body: "old"}, {ID: 7, Body: "system", System: true}, {ID: 8, Body: "ask for new change"}} {
		f.note = n
		if err = e.discover(ctx, f.project, nil); err != nil {
			t.Fatal(err)
		}
		rows, err := db.QueryRun().All(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("query %v %v", rows, err)
		}
		got := rows[0]
		if n.ID < 8 {
			if got.Status != Blocked || got.NoteCursor != 6 {
				t.Fatal("stale or system comment resumed job")
			}
			continue
		}
		if got.Status != Queued || got.NoteCursor != 8 || got.Rounds != 0 || got.Position != 1 || got.Feedback != n.Body || got.RepairTrigger != "Operator requested changes: "+n.Body || slices.Contains(f.issue.Labels, issues.Changes) {
			t.Fatalf("request changes: %+v %v", got, f.issue.Labels)
		}
	}
}

func TestVerificationRejectsChangedCheckoutAndNeverChecksADifferentHead(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := model.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e := Engine{Cfg: config.Config{StateDir: dir}, Store: db}
	r := model.Run{TicketKey: "2/3", ProjectID: 2, IssueID: 3}
	if err = r.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	work := e.workspace(&r)
	if err = os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"git", "init", "-q"}, {"git", "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		if _, err = command(ctx, work, args...); err != nil {
			t.Fatal(err)
		}
	}
	r.Head = "outdated"
	snap := Snapshot{Policy: config.Policy{Verify: "touch changed"}}
	if ok, err := e.check(ctx, &r, snap, "base"); ok || err == nil || !strings.Contains(err.Error(), "HEAD") {
		t.Fatalf("stale head: %v %v", ok, err)
	}
	if _, err = os.Stat(filepath.Join(work, "changed")); !os.IsNotExist(err) {
		t.Fatal("ran command on wrong revision")
	}
	r.Head, err = command(ctx, work, "git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := e.check(ctx, &r, snap, "base"); ok || err == nil || !strings.Contains(err.Error(), "changed the checkout") || r.Base != "" {
		t.Fatalf("dirty verification: %v %v", ok, err)
	}
}

type dependencyForge struct {
	*forgeFixture
	state string
}

func (f *dependencyForge) Ticket(_ context.Context, project, issue int64) (issues.Ticket, error) {
	if project != 8 || issue != 9 {
		return issues.Ticket{}, fmt.Errorf("unexpected dependency lookup %d/%d", project, issue)
	}
	return issues.Ticket{ID: 9, State: f.state}, nil
}

func TestCrossProjectDependenciesRequireTheDeclaredCompletionState(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := model.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project := issues.Project{ID: 2, Name: "group/app"}
	f := &dependencyForge{forgeFixture: &forgeFixture{project: project}, state: "opened"}
	e := &Engine{Store: db, Forge: f, projects: []issues.Project{project, {ID: 8, Name: "group/lib"}, {ID: 12, Name: "group/lib", Account: "other"}, {ID: 13, Name: "group/external", Account: "other"}}}
	row := model.Run{TicketKey: "8/9", ProjectID: 8, IssueID: 9, Status: Ready}
	if err := row.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	check := func(reference, state string, want, fail bool) {
		t.Helper()
		block := fmt.Sprintf("```yaml\ngomlin:\n  execution: executable\n  depends_on:\n    - issue: '%s'\n      required_state: %s\n```", reference, state)
		ok, err := e.eligible(ctx, project, issues.Ticket{Body: block}, model.Run{})
		if ok != want || (err != nil) != fail {
			t.Fatalf("%s %s: %v %v", reference, state, ok, err)
		}
	}
	check("other/unavailable#9", "closed", false, true)
	check("group/external#9", "closed", false, true)
	check("group/lib#9", "closed", false, false)
	f.state = "closed"
	check("group/lib#9", "closed", true, false)
	check("group/lib#9", "merged", false, false)
	row.Status = Merged
	if err := row.Update(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	check("group/lib#9", "merged", true, false)
	check("#9", "merged", false, false)
}

type loginFailure struct{}

func (loginFailure) Error() string                { return "provider session expired" }
func (loginFailure) AuthenticationRequired() bool { return true }

type expiringForge struct {
	*familyForge
	attempts int
}

func (f *expiringForge) EnsureMR(ctx context.Context, pid int64, source, target, title, body string) (issues.MR, error) {
	f.attempts++
	if f.attempts == 1 {
		return issues.MR{}, loginFailure{}
	}
	return f.familyForge.EnsureMR(ctx, pid, source, target, title, body)
}

func TestExpiredLoginKeepsReservationAndRetriesWithoutChargingARepair(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev"}, 0)
	f := &expiringForge{familyForge: base}
	f.tickets[7] = issues.Ticket{ID: 7, Title: "Task", Body: "answer-fixture", State: "opened", Labels: []string{issues.Ready}}

	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	heldLogin := false
	for range 8 {
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		view, err := e.Overview(ctx)
		if err != nil || view.Error != "" || len(view.Jobs) != 1 {
			t.Fatalf("overview %+v, %v", view, err)
		}
		job := view.Jobs[0]
		if job.Status == Auth {
			if heldLogin || view.ReservedRunners != 1 || job.Rounds != 0 || job.Detail != "provider session expired" {
				t.Fatalf("login hold: %+v", view)
			}
			heldLogin = true
			e, err = New(ctx, cfg, f, db)
			if err != nil {
				t.Fatal(err)
			}
		}
		if job.Status == Ready && heldLogin && job.Rounds == 0 && view.ReservedRunners == 0 && f.attempts == 2 {
			if len(job.Sessions) != 1 || job.Sessions[0].Role != "dev" {
				t.Fatalf("expected one developer turn, got %+v", job.Sessions)
			}
			return
		}
	}
	t.Fatal("ticket did not recover after provider login was restored")
}

func TestSamePlannerRoutesFailureWithOnlyBoundLeadSkills(t *testing.T) {
	cfg, f := repairFixture(t, []string{"dev", "ci"}, 1)
	cfg.Policy.Lead = "john"
	cfg.Policy.Planner = "john"
	cfg.Policy.Roles["john"] = config.Role{Kind: "planner", Agent: "test", Skills: []string{"grill"}, SkillsByTask: map[string][]string{config.Repair: {"route"}}}
	f.project.Policy = cfg.Policy
	cfg.Skills = map[string]config.Skill{}
	for name, text := range map[string]string{"grill": "INTERVIEW-INSTRUCTIONS", "route": "ROUTING-ONLY"} {
		path := filepath.Join(t.TempDir(), "SKILL.md")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		cfg.Skills[name] = config.Skill{Path: path}
	}
	ctx := t.Context()
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, failedPipelineForge{f}, db)
	if err != nil {
		t.Fatal(err)
	}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Title: "Example", Body: "answer-fixture", Labels: []string{issues.Ready}}
	for range 2 {
		if err = e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	rows, err := db.QueryRun().All(ctx)
	if err != nil || len(rows) != 1 || rows[0].Status != Running || rows[0].Position != 0 || rows[0].Rounds != 1 || !strings.Contains(rows[0].Detail, "Repair the failed verification") {
		t.Fatal(rows, err)
	}
	view, err := e.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sessions := view.Jobs[0].Sessions
	if len(sessions) != 2 || sessions[1].Decision != "repair_routed" || !strings.Contains(sessions[1].Message, "Repair the failed verification") {
		t.Fatalf("missing lead decision: %+v", sessions)
	}
}

func TestCancelledTurnBlocksWithoutAutomaticRepair(t *testing.T) {
	ctx := t.Context()
	cfg, forge := repairFixture(t, []string{"dev"}, 2)
	forge.tickets[1] = issues.Ticket{ID: 1, Title: "Dashboard", Body: "cancelled-turn-fixture", State: "opened", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, forge, db)
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	v, err := e.Overview(ctx)
	if err != nil || len(v.Jobs) != 1 {
		t.Fatalf("overview %+v, %v", v, err)
	}
	ctxFile := filepath.Join(cfg.StateDir, "checkouts", "5-1", ".git", "gomlin-ticket.json")
	body, err := os.ReadFile(ctxFile)
	if err != nil || !strings.Contains(string(body), "cancelled-turn-fixture") {
		t.Fatalf("ticket context: %q, %v", body, err)
	}
	j := v.Jobs[0]
	if j.Status != Blocked || j.Rounds != 0 || len(j.Sessions) != 1 || j.Live != nil || v.Workers != 0 || v.ReservedRunners != 0 {
		t.Fatalf("interruption retried or held capacity: %+v", v)
	}
	if j.ProjectName != forge.project.Name || j.RepairLimit == nil || *j.RepairLimit != 2 || j.Sessions[0].StartedAt == 0 || j.Sessions[0].Outcome != j.Detail || !strings.Contains(j.Detail, "declined permission: Run a command") {
		t.Fatalf("missing ticket diagnostics: %+v", j)
	}
	for _, want := range []string{"Requested command: git commit -m fixture", "Write the staged changes", "Gomlin policy:"} {
		if !strings.Contains(j.Detail, want) {
			t.Errorf("missing %q in %q", want, j.Detail)
		}
	}
	if j.Cost.Tokens != 35 || j.Cost.TokenSessions != 1 {
		t.Fatalf("cancelled usage lost: %+v", j.Cost)
	}
}
