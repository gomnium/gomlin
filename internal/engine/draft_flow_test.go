package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/issues/providers/gitlab"
	"github.com/gomnium/gomlin/internal/model"
)

var errDraftUnavailable = errors.New("Draft update unavailable")

type draftForge struct {
	*familyForge
	adopt                 int64
	publicationErr        error
	failDraft             bool
	draftClient           *gitlab.Client
	draftLogin            bool
	failReady             bool
	failReadyLabelRemoval bool
	onReadyLabel          func()
	passedCI              string
	checkedCI             string
	publications          int
}

func (f *draftForge) FindOpenMR(ctx context.Context, pid int64, src, dst string) (issues.MR, error) {
	if f.adopt != 0 {
		f.publications++
		m, err := f.GetMR(ctx, pid, f.adopt)
		if err != nil {
			return m, err
		}
		return m, f.publicationErr
	}
	return f.familyForge.FindOpenMR(ctx, pid, src, dst)
}

func (f *draftForge) SetMRDraft(ctx context.Context, pid int64, m issues.MR, draft bool) error {
	if draft && f.draftLogin {
		return loginFailure{}
	}
	if (draft && f.failDraft) || (!draft && f.failReady) {
		return errDraftUnavailable
	}
	if draft && f.draftClient != nil {
		if err := f.draftClient.SetDraft(ctx, pid, m.ID, true, gitlab.MergeRequest{}); err != nil {
			return err
		}
	}
	return f.familyForge.SetMRDraft(ctx, pid, m, draft)
}

func (f *draftForge) Labels(ctx context.Context, pid, id int64, add string, remove []string) error {
	if f.failReadyLabelRemoval && slices.Contains(remove, issues.ReadyToMerge) {
		f.failReadyLabelRemoval = false
		return errDraftUnavailable
	}
	if add == issues.ReadyToMerge && f.onReadyLabel != nil {
		f.onReadyLabel()
	}
	return f.familyForge.Labels(ctx, pid, id, add, remove)
}

func (f *draftForge) PipelineState(_ context.Context, _, _ int64, head string) (string, error) {
	f.checkedCI = head
	if head == f.passedCI {
		return "success", nil
	}
	return "pending", nil
}

func TestDraftAdoptionAndCandidateChecksSurviveProviderFailureAndRestart(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev", "review", "ci"}, 1)
	review := cfg.Policy.Roles["dev"]
	review.Kind = "reviewer"
	cfg.Policy.Roles["review"] = review
	cfg.Policy.Verify = "test -s result.txt && git rev-parse HEAD >> .git/verified-heads"
	base.project.Policy = cfg.Policy
	f := &draftForge{familyForge: base, adopt: 17, failDraft: true}
	const branch = "gomlin/issue-1"
	if _, err := command(ctx, base.project.Clone, "git", "branch", branch, "main"); err != nil {
		t.Fatal(err)
	}
	previousHead, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
	if err != nil {
		t.Fatal(err)
	}
	const mrURL = "https://gitlab.example/project/-/merge_requests/17"
	f.requests[17] = issues.MR{ID: 17, URL: mrURL, Source: branch, Target: "main", State: "opened"}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Body: "answer-fixture", Labels: []string{issues.Ready}}

	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	newEngine := func() *Engine {
		e, err := New(ctx, cfg, f, db)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := newEngine()
	restart := func() {
		t.Helper()
		db.Close()
		db, err = model.Open(ctx, cfg.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		e = newEngine()
	}
	poll := func() (Job, error) {
		t.Helper()
		err := e.cycle(ctx)
		e.Wait()
		v, readErr := e.Overview(ctx)
		if readErr != nil || len(v.Jobs) != 1 {
			t.Fatalf("overview = %+v, %v", v, readErr)
		}
		return v.Jobs[0], err
	}
	pollOK := func() Job {
		t.Helper()
		j, err := poll()
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if j := pollOK(); j.MR != 17 || j.MRURL != mrURL || len(j.Sessions) != 1 || j.Rounds != 0 || f.requests[17].Draft {
		t.Fatalf("failed adoption Draft update = %+v, MR %+v", j, f.requests[17])
	}
	if head, err := command(ctx, base.project.Clone, "git", "rev-parse", branch); err != nil || head != previousHead {
		t.Fatalf("failed Draft adoption moved the remote branch to %s, %v", head, err)
	}
	if j, err := poll(); !errors.Is(err, errDraftUnavailable) || len(j.Sessions) != 1 {
		t.Fatalf("failed Draft retry = %+v, %v", j, err)
	}

	restart()
	f.failDraft = false
	if j := pollOK(); !f.requests[17].Draft || j.Stage != "review" || len(j.Sessions) != 1 || f.publications != 1 {
		t.Fatalf("restarted publication = %+v, MR %+v, publications %d", j, f.requests[17], f.publications)
	}
	if j := pollOK(); j.Stage != "ci" || len(j.Sessions) != 2 || !f.requests[17].Draft {
		t.Fatalf("review handoff = %+v, MR %+v", j, f.requests[17])
	}
	if j := pollOK(); j.Stage != "ci" || j.Status == Ready || !f.requests[17].Draft || f.checkedCI == "" {
		t.Fatalf("pending required CI = %+v, MR %+v", j, f.requests[17])
	}
	oldHead := f.checkedCI
	f.passedCI = oldHead
	pollOK() // Advance the CI stage.
	f.failReady = true
	if j := pollOK(); j.Status == Ready || j.Rounds != 0 || !f.requests[17].Draft || len(j.Sessions) != 2 {
		t.Fatalf("failed readiness update = %+v, MR %+v", j, f.requests[17])
	}
	f.failReady = false
	if j := pollOK(); j.Status != Ready || f.requests[17].Draft {
		t.Fatalf("confirmed readiness = %+v, MR %+v", j, f.requests[17])
	}

	redrafted := f.requests[17]
	redrafted.Draft = true
	f.requests[17] = redrafted
	f.passedCI = ""
	f.checkedCI = ""
	if j := pollOK(); j.Status == Ready || !f.requests[17].Draft || len(j.Sessions) != 2 || j.Rounds != 0 || f.checkedCI != oldHead || slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("redrafted candidate with pending CI = %+v, MR %+v, checked CI %q", j, f.requests[17], f.checkedCI)
	}
	f.passedCI = oldHead
	if j := pollOK(); j.Status != Ready || f.requests[17].Draft || len(j.Sessions) != 2 {
		t.Fatalf("verified candidate reconciliation = %+v, MR %+v", j, f.requests[17])
	}

	// An operator's remote edit changes the candidate without changing the MR.
	editCandidate := func() string {
		t.Helper()
		for _, args := range [][]string{{"git", "switch", branch}, {"git", "commit", "--allow-empty", "-m", "remote edit"}, {"git", "switch", "main"}} {
			if _, err := command(ctx, base.project.Clone, args...); err != nil {
				t.Fatal(err)
			}
		}
		head, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
		if err != nil {
			t.Fatal(err)
		}
		return head
	}
	// Change the head while polling restores readiness and updates the issue.
	redrafted.Draft = true
	f.requests[17] = redrafted
	base.tickets[1] = issues.Ticket{ID: 1, State: "opened"}
	f.onReadyLabel = func() {
		f.onReadyLabel = nil
		editCandidate()
	}
	f.failReadyLabelRemoval = true
	if j, err := poll(); !errors.Is(err, errDraftUnavailable) || j.Status != Queued || !f.requests[17].Draft || !slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("failed label removal = %+v, labels %v, %v", j, f.tickets[1].Labels, err)
	}
	restart()
	if j := pollOK(); j.Status == Ready || !f.requests[17].Draft || slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("changed candidate after label retry = %+v, MR %+v", j, f.requests[17])
	}
	pollOK() // Review the fetched commit.
	if j := pollOK(); j.Stage != "ci" || len(j.Sessions) != 3 || f.checkedCI == oldHead || !f.requests[17].Draft {
		t.Fatalf("changed candidate checks = %+v, CI head %s", j, f.checkedCI)
	}
	f.passedCI = f.checkedCI
	pollOK()
	if j := pollOK(); j.Status != Ready || j.MR != 17 || j.Rounds != 0 || f.requests[17].Draft {
		t.Fatalf("new candidate readiness = %+v, MR %+v", j, f.requests[17])
	}
	dir := e.workspace(&model.Run{ProjectID: 5, IssueID: 1})
	verified, err := command(ctx, dir, "cat", filepath.Join(".git", "verified-heads"))
	if err != nil || verified != oldHead+"\n"+f.passedCI {
		t.Fatalf("verified commits = %q, %v", verified, err)
	}

	// Reconciliation must retry a verified promotion even with no free runner.
	e.manual["occupied"] = 5
	redrafted = f.requests[17]
	redrafted.Draft = true
	f.requests[17] = redrafted
	f.failReady = true
	if j, err := poll(); !errors.Is(err, errDraftUnavailable) || j.Status == Ready || !f.requests[17].Draft || slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("failed reconciliation promotion = %+v, MR %+v, %v", j, f.requests[17], err)
	}
	restart()
	e.manual["occupied"] = 5
	f.failReady = false
	if j := pollOK(); j.Status != Ready || f.requests[17].Draft || len(j.Sessions) != 3 || j.Rounds != 0 || !slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("promotion with the runner occupied = %+v, MR %+v", j, f.requests[17])
	}
	delete(e.manual, "occupied")

	requestedHead := editCandidate()
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Labels: []string{issues.Changes}}
	f.note = issues.Note{ID: 1, Body: "Please revise this candidate."}
	f.failDraft = true
	if j, err := poll(); !errors.Is(err, errDraftUnavailable) || j.Status == Ready || len(j.Sessions) != 3 || j.Rounds != 0 {
		t.Fatalf("failed Draft before requested changes = %+v, %v", j, err)
	}
	pending, err := db.QueryRun().All(ctx)
	if err != nil || len(pending) != 1 || pending[0].NoteCursor != f.note.ID || pending[0].Feedback != f.note.Body {
		t.Fatalf("pending change request did not retain operator feedback: %+v, %v", pending, err)
	}
	head, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
	if err != nil || head != requestedHead {
		t.Fatalf("remote branch moved before Draft confirmation: %s, %v", head, err)
	}
	f.failDraft = false
	if j := pollOK(); !f.requests[17].Draft || j.Status == Ready || j.MR != 17 || len(j.Sessions) != 4 || j.Sessions[3].Role != "dev" {
		t.Fatalf("resumed changes = %+v, MR %+v", j, f.requests[17])
	}
	publishedHead, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
	if err != nil || publishedHead == requestedHead {
		t.Fatalf("developer candidate was not published: %s, %v", publishedHead, err)
	}
	if _, err := command(ctx, base.project.Clone, "git", "merge-base", "--is-ancestor", requestedHead, publishedHead); err != nil {
		t.Fatalf("published candidate omitted the remote edit: %v", err)
	}
	result, err := command(ctx, dir, "git", "show", "HEAD:result.txt")
	if err != nil || !strings.Contains(result, f.note.Body) {
		t.Fatalf("developer did not receive operator feedback: %q, %v", result, err)
	}
	runs, err := db.QueryRun().All(ctx)
	if err != nil || len(runs) != 1 || runs[0].NoteCursor != f.note.ID {
		t.Fatalf("operator comment was not routed to development: %+v, %v", runs, err)
	}
}

func TestUnconfirmedGitLabDraftLeavesPublicationPending(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev"}, 1)
	const branch = "gomlin/issue-1"
	if _, err := command(ctx, base.project.Clone, "git", "branch", branch, "main"); err != nil {
		t.Fatal(err)
	}
	previousHead, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var payload map[string]string
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload) != 1 || payload["title"] != "Draft: Operator title" {
				t.Errorf("Draft retry changed the operator's title: %v, %v", payload, err)
			}
		}
		json.NewEncoder(w).Encode(gitlab.MergeRequest{IID: 17, State: "opened", Title: "Draft: Operator title", Draft: false})
	}))
	defer server.Close()
	client, err := gitlab.New(server.URL, "test-token", true)
	if err != nil {
		t.Fatal(err)
	}
	f := &draftForge{familyForge: base, adopt: 17, draftClient: client}
	f.requests[17] = issues.MR{ID: 17, Source: branch, Target: "main", State: "opened"}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Body: "answer-fixture", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.cycle(ctx); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	head, err := command(ctx, base.project.Clone, "git", "rev-parse", branch)
	if err != nil || head != previousHead {
		t.Errorf("unconfirmed Draft moved the remote branch to %s, want %s, error %v", head, previousHead, err)
	}
	v, err := e.Overview(ctx)
	if err != nil || len(v.Jobs) != 1 || v.Jobs[0].MR != 17 || v.Jobs[0].Rounds != 0 || v.Jobs[0].Status == Ready {
		t.Fatalf("publication after unconfirmed Draft = %+v, %v", v, err)
	}
}

func TestPublicationTargetMismatchBlocksAndReleasesCapacity(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev"}, 1)
	f := &draftForge{familyForge: base, adopt: 17, publicationErr: issues.ErrMRTarget}
	const branch = "gomlin/issue-1"
	if _, err := command(ctx, base.project.Clone, "git", "branch", branch, "main"); err != nil {
		t.Fatal(err)
	}
	f.requests[17] = issues.MR{ID: 17, Source: branch, Target: "other", State: "opened"}
	f.tickets[1] = issues.Ticket{ID: 1, Title: "Task", Body: "answer-fixture", State: "opened", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		v, err := e.Overview(ctx)
		if err != nil || len(v.Jobs) != 1 {
			t.Fatalf("overview = %+v, %v", v, err)
		}
		j := v.Jobs[0]
		if j.Status != Blocked || v.ReservedRunners != 0 || j.MR != 17 || j.Rounds != 0 || len(j.Sessions) != 1 || f.publications != 1 {
			t.Fatalf("mismatch hold = %+v, publications %d", v, f.publications)
		}
		const detail = "MR !17 has branches gomlin/issue-1 → other, expected gomlin/issue-1 → main"
		if j.Detail != detail {
			t.Fatalf("mismatch detail = %q, want %q", j.Detail, detail)
		}
	}
	if !f.requests[17].Draft {
		t.Fatal("polling did not restore Draft on the blocked MR")
	}
}

func TestDraftLoginResumesPublicationAndClosedMRReleasesRunner(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev", "ci"}, 1)
	f := &draftForge{familyForge: base, adopt: 17, draftLogin: true}
	const branch = "gomlin/issue-1"
	if _, err := command(ctx, base.project.Clone, "git", "branch", branch, "main"); err != nil {
		t.Fatal(err)
	}
	f.requests[17] = issues.MR{ID: 17, Source: branch, Target: "main", State: "opened"}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Body: "answer-fixture", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	poll := func(wantErr error) Overview {
		t.Helper()
		if err := e.cycle(ctx); !errors.Is(err, wantErr) {
			t.Fatalf("poll error = %v, want %v", err, wantErr)
		}
		e.Wait()
		v, err := e.Overview(ctx)
		if err != nil || len(v.Jobs) == 0 {
			t.Fatalf("overview = %+v, %v", v, err)
		}
		slices.SortFunc(v.Jobs, func(a, b Job) int { return a.Issue - b.Issue })
		return v
	}
	if v := poll(nil); v.Jobs[0].Status != Auth || v.Jobs[0].Rounds != 0 || len(v.Jobs[0].Sessions) != 1 {
		t.Fatalf("Draft login checkpoint = %+v", v)
	}
	if v := poll(loginFailure{}); v.Jobs[0].Status != Auth || len(v.Jobs[0].Sessions) != 1 {
		t.Fatalf("Draft login reconciliation = %+v", v)
	}
	f.draftLogin = false
	if v := poll(nil); v.Jobs[0].Stage != "ci" || len(v.Jobs[0].Sessions) != 1 || !f.requests[17].Draft {
		t.Fatalf("publication after login = %+v", v)
	}
	f.tickets[2] = issues.Ticket{ID: 2, State: "opened", Body: "answer-fixture", Labels: []string{issues.Ready}}
	if v := poll(nil); len(v.Jobs) != 2 || v.Jobs[1].Status != Queued {
		t.Fatalf("second ticket did not queue behind required CI = %+v", v)
	}
	m := f.requests[17]
	m.State = "closed"
	f.requests[17] = m
	f.adopt = 0
	if v := poll(nil); v.Jobs[0].Status != Blocked || v.Jobs[0].Rounds != 0 || len(v.Jobs[0].Sessions) != 1 || len(v.Jobs[1].Sessions) != 1 {
		t.Fatalf("closed MR did not release the runner = %+v", v)
	}
}

func TestRetargetedReadyMRRetriesLabelRemoval(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev"}, 1)
	f := &draftForge{familyForge: base}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Body: "answer-fixture", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	poll := func(want error) Overview {
		t.Helper()
		if err := e.cycle(ctx); !errors.Is(err, want) {
			t.Fatalf("poll error = %v, want %v", err, want)
		}
		e.Wait()
		v, err := e.Overview(ctx)
		if err != nil || len(v.Jobs) != 1 {
			t.Fatalf("overview = %+v, %v", v, err)
		}
		return v
	}
	poll(nil)
	ready := poll(nil).Jobs[0]
	if ready.Status != Ready || !slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("expected labeled Ready ticket, got %+v, labels %v", ready, f.tickets[1].Labels)
	}
	id := int64(ready.MR)
	m := f.requests[id]
	m.Target = "other"
	f.requests[id] = m
	f.failReadyLabelRemoval = true
	if j := poll(errDraftUnavailable).Jobs[0]; j.Status != Blocked || !f.requests[id].Draft || !slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("retarget after failed cleanup = %+v, MR %+v, labels %v", j, f.requests[id], f.tickets[1].Labels)
	}
	v := poll(nil)
	if j := v.Jobs[0]; j.Status != Blocked || j.Rounds != ready.Rounds || len(j.Sessions) != len(ready.Sessions) || v.ReservedRunners != 0 || !f.requests[id].Draft || slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("retarget after retry = %+v, MR %+v, labels %v", j, f.requests[id], f.tickets[1].Labels)
	}
}

func TestSecondReviewerCanBlockDraftPromotion(t *testing.T) {
	ctx := t.Context()
	cfg, base := repairFixture(t, []string{"dev", "review", "review2", "ci"}, 1)
	reviewer := cfg.Policy.Roles["dev"]
	reviewer.Kind = "reviewer"
	cfg.Policy.Roles["review"] = reviewer
	cfg.Policy.Roles["review2"] = reviewer
	base.project.Policy = cfg.Policy
	f := &draftForge{familyForge: base}
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened", Title: "second-review-fixture", Body: "answer-fixture\n\n## Acceptance criteria\n\n1. The second check passes.", Labels: []string{issues.Ready}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	poll := func() model.Run {
		t.Helper()
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		runs, err := db.QueryRun().All(ctx)
		if err != nil || len(runs) != 1 {
			t.Fatalf("expected one run, got %+v, %v", runs, err)
		}
		return runs[0]
	}
	published := poll()
	f.passedCI = published.Head
	poll() // First reviewer passes.
	poll() // Second reviewer must run before CI.
	run := poll()
	record, err := readReview(&run)
	if err != nil || len(record.open()) != 1 || record.open()[0].ID != "second" || !f.requests[int64(run.MergeRequest)].Draft || run.Status == Ready || f.checkedCI != "" {
		t.Fatalf("second reviewer must block promotion before CI: status %s, Draft %v, CI %q, review %+v, error %v", run.Status, f.requests[int64(run.MergeRequest)].Draft, f.checkedCI, record, err)
	}
}
