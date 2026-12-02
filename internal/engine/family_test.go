package engine

import (
	"context"
	"database/sql"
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
)

type familyForge struct {
	forgeFixture
	tickets            map[int64]issues.Ticket
	requests           map[int64]issues.MR
	merges             []string
	mergeErr           error
	advanceBeforeMerge bool
	advancedHead       string
	checkedHeads       []string
	closeErr           error
	closeAttempts      []int64
}

func (f *familyForge) Ticket(ctx context.Context, pid, id int64) (issues.Ticket, error) {
	return f.tickets[id], nil
}
func (f *familyForge) Tickets(ctx context.Context, pid int64, label string) ([]issues.Ticket, error) {
	var out []issues.Ticket
	for _, v := range f.tickets {
		if v.State == "opened" && slices.Contains(v.Labels, label) {
			out = append(out, v)
		}
	}
	return out, nil
}
func (f *familyForge) Save(ctx context.Context, pid, id int64, title, body, label string) (issues.Ticket, error) {
	if id == 0 {
		id = int64(len(f.tickets) + 1)
	}
	t := issues.Ticket{ID: id, State: "opened", Title: title, Body: body, URL: fmt.Sprintf("issue/%d", id)}
	if label != "" {
		t.Labels = []string{label}
	}
	f.tickets[id] = t
	return t, nil
}
func (f *familyForge) Labels(ctx context.Context, pid, id int64, add string, remove []string) error {
	v := f.tickets[id]
	v.Labels = slices.DeleteFunc(v.Labels, func(s string) bool { return slices.Contains(remove, s) })
	if add != "" && !slices.Contains(v.Labels, add) {
		v.Labels = append(v.Labels, add)
	}
	f.tickets[id] = v
	return nil
}
func (f *familyForge) Link(context.Context, int64, int64, []int64) error { return nil }
func (f *familyForge) CloseTicket(ctx context.Context, pid, id int64) error {
	f.closeAttempts = append(f.closeAttempts, id)
	if f.closeErr != nil {
		err := f.closeErr
		f.closeErr = nil
		return err
	}
	t := f.tickets[id]
	t.State = "closed"
	f.tickets[id] = t
	return nil
}
func (f *familyForge) EnsureBranch(ctx context.Context, pid int64, name, ref string) error {
	if _, err := command(ctx, f.project.Clone, "git", "rev-parse", "--verify", "refs/heads/"+name); err == nil {
		return nil
	}
	_, err := command(ctx, f.project.Clone, "git", "branch", name, ref)
	return err
}
func (f *familyForge) EnsureMR(ctx context.Context, pid int64, src, dst, title, body string) (issues.MR, error) {
	m, err := f.forgeFixture.EnsureMR(ctx, pid, src, dst, title, body)
	if err != nil {
		return m, err
	}
	m.ID = int64(len(f.requests) + 1)
	for _, x := range f.requests {
		if x.Source == src {
			m.ID = x.ID
		}
	}
	f.requests[m.ID] = m
	return m, nil
}
func (f *familyForge) GetMR(ctx context.Context, pid, id int64) (issues.MR, error) {
	return f.remoteCandidate(ctx, f.requests[id])
}
func (f *familyForge) SetMRDraft(ctx context.Context, pid int64, expected issues.MR, draft bool) error {
	m, err := f.GetMR(ctx, pid, expected.ID)
	if err != nil {
		return err
	}
	if m.State != "opened" || (!draft && (m.Head != expected.Head || m.Source != expected.Source || m.Target != expected.Target)) {
		return fmt.Errorf("cannot update Draft for %+v", m)
	}
	m.Draft = draft
	f.requests[m.ID] = m
	return nil
}
func (f *familyForge) PipelineState(_ context.Context, _, _ int64, head string) (string, error) {
	f.checkedHeads = append(f.checkedHeads, head)
	return "success", nil
}
func (f *familyForge) MergeChild(ctx context.Context, pid, id, parent int64, sha, final string) error {
	if f.mergeErr != nil {
		return f.mergeErr
	}
	m := f.requests[id]
	if f.advanceBeforeMerge && !m.Draft && m.Source == "gomlin/issue-2" {
		f.advanceBeforeMerge = false
		head, err := command(ctx, f.project.Clone, "git", "commit-tree", sha+"^{tree}", "-p", sha, "-m", "External candidate")
		if err != nil {
			return err
		}
		if _, err := command(ctx, f.project.Clone, "git", "update-ref", "refs/heads/"+m.Source, head, sha); err != nil {
			return err
		}
		f.advancedHead = head
	}
	m, err := f.GetMR(ctx, pid, id)
	if err != nil {
		return err
	}
	if m.Target != fmt.Sprintf("gomlin/plan-%d", parent) || m.Target == final || sha != m.Head || m.Draft {
		return fmt.Errorf("wrong target: %+v", m)
	}
	if sha == f.advancedHead && !slices.Contains(f.checkedHeads, sha) {
		return fmt.Errorf("child candidate %s has not passed CI", sha)
	}
	if _, err := command(ctx, f.project.Clone, "git", "branch", "-f", m.Target, sha); err != nil {
		return err
	}
	m.State = "merged"
	f.requests[id] = m
	f.merges = append(f.merges, m.Source)
	return nil
}
func TestDraftThenSplitDependencyAndFinalReview(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.test")
	}
	repo := t.TempDir()
	for _, a := range [][]string{{"git", "init", "-b", "main"}, {"git", "commit", "--allow-empty", "-m", "start"}} {
		if _, err := command(ctx, repo, a...); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit := 1
	cfg := config.Config{StateDir: t.TempDir(), MaxTickets: 1, MaxRunners: 1, PollSeconds: 5, Profiles: map[string]config.Profile{"test": {Provider: "local", Command: []string{exe, "-test.run=^TestWorkflowAdapter$", "--", "fixture-adapter"}}}}
	cfg.Policy = config.Policy{Planner: "p", Roles: map[string]config.Role{"p": {Kind: "planner", Agent: "test"}, "dev": {Kind: "developer", Agent: "test"}, "review": {Kind: "reviewer", Agent: "test"}}, Workflow: []string{"dev", "review", "ci"}, RepairLimit: &limit, MaxTickets: 1, MaxRunners: 1, Target: "main", Verify: "test -s result.txt"}
	f := &familyForge{forgeFixture: forgeFixture{project: issues.Project{ID: 9, Name: "g/p", Branch: "main", Clone: repo, Policy: cfg.Policy}}, tickets: map[int64]issues.Ticket{}, requests: map[int64]issues.MR{}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	p := NewPlanner(e)
	defer p.Stop()
	open := func(draft int64) Conversation {
		t.Helper()
		s, err := p.Open(ctx, 9, draft)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := p.get(s.ID)
		v.wg.Wait()
		s, err = p.Get(s.ID)
		if err != nil || !s.Connected {
			t.Fatalf("opening: %+v %v", s, err)
		}
		return s
	}
	s := open(0)
	if err := p.Send(s.ID, "My draft title-fixture"); err != nil {
		t.Fatal(err)
	}
	first, _ := p.get(s.ID)
	first.wg.Wait()
	saved, err := p.Save(ctx, s.ID, "draft", "")
	if err != nil || f.tickets[1].Title != "Plan the next change" || !slices.Contains(f.tickets[1].Labels, issues.Draft) {
		t.Fatalf("draft: %v", err)
	}
	if saved.Issue != 1 || saved.URL != f.tickets[1].URL {
		t.Fatalf("draft receipt: %+v", saved)
	}
	if retry, err := p.Save(ctx, s.ID, "draft", ""); err != nil || retry != saved {
		t.Fatalf("retried draft receipt: %+v, %v", retry, err)
	}
	p.Close(s.ID)
	s = open(1)
	if s.Input != "You\nMy draft title-fixture\n\nPlanner\nI checked the logo.\n\n1. **Which mascot?**" || len(s.Messages) != 0 {
		t.Fatalf("reopen: %+v", s)
	}
	if err = p.Send(s.ID, s.Input+" split-fixture"); err != nil {
		t.Fatal(err)
	}
	session, _ := p.get(s.ID)
	session.wg.Wait()
	s, err = p.Get(s.ID)
	if err != nil || s.Error != "" || s.Preview != nil || len(s.Messages) != 2 || s.Messages[1].Text != "Should B wait for A to merge?" {
		t.Fatalf("expected a draft-specific question: %+v, %v", s, err)
	}
	if _, err = p.Save(ctx, s.ID, "queue", ""); err == nil {
		t.Fatal("unanswered draft could be queued")
	}
	if err = p.Send(s.ID, "Yes, split-fixture"); err != nil {
		t.Fatal(err)
	}
	session.wg.Wait()
	saved, err = p.Save(ctx, s.ID, "queue", "")
	if err != nil || saved.Issue != 1 || saved.URL != f.tickets[1].URL {
		t.Fatalf("queued receipt: %+v, %v", saved, err)
	}
	if len(f.tickets) != 3 || slices.Contains(f.tickets[1].Labels, issues.Draft) {
		t.Fatalf("published: %+v", f.tickets)
	}
	f.mergeErr = errors.New("child merge rejected")
	sawRepair, sawRetry, sawMergeLogin, sawHeadChange := false, false, false, false
	for range 24 {
		if err = e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		v, err := e.Overview(ctx)
		if err != nil || v.Error != "" {
			t.Fatalf("worker: %v %s", err, v.Error)
		}

		for _, j := range v.Jobs {
			if j.Issue != 2 {
				continue
			}
			switch {
			case !sawRepair && j.Rounds == 1 && j.Stage == "dev" && j.Status == Running:
				sawRepair = true
				f.mergeErr = issues.ErrChildMergeRetry
			case sawRepair && !sawRetry && strings.Contains(j.Detail, issues.ErrChildMergeRetry.Error()):
				if j.Rounds != 1 || j.Status != Running || len(j.Sessions) != 4 {
					t.Fatalf("transient merge failure restarted checks or consumed repair: %+v", j)
				}
				sawRetry = true
				f.mergeErr = loginFailure{}
			case j.Status == Auth && j.Rounds == 1:
				sawMergeLogin = true
				f.mergeErr = nil
				f.advanceBeforeMerge = true
			case f.advancedHead != "" && !sawHeadChange:
				sawHeadChange = true
				if j.Status != Running || j.Rounds != 1 || j.Stage != "review" || !f.requests[1].Draft {
					t.Fatalf("changed child candidate must return to Draft review at the repair limit: %+v, MR %+v", j, f.requests[1])
				}
			}
		}
		if slices.ContainsFunc(v.Jobs, func(j Job) bool { return j.Issue == 1 && j.Status == Ready }) {
			break
		}
	}
	if !sawRepair || !sawRetry {
		t.Fatalf("expected bounded repair and transient retry, got repair=%v retry=%v", sawRepair, sawRetry)
	}
	if !sawMergeLogin {
		t.Fatal("expired child merge login did not hold the ticket")
	}
	if !sawHeadChange || !slices.Contains(f.checkedHeads, f.advancedHead) {
		t.Fatalf("changed child head %q was not checked, pipelines checked %v", f.advancedHead, f.checkedHeads)
	}
	if strings.Join(f.merges, ",") != "gomlin/issue-2,gomlin/issue-3" || len(f.requests) != 3 || f.body != "Closes #1" || f.tickets[1].State != "opened" || f.tickets[2].State != "closed" || f.tickets[3].State != "closed" || !slices.Contains(f.tickets[1].Labels, issues.ReadyToMerge) {
		t.Fatalf("split results: merges=%v mrs=%+v tickets=%+v", f.merges, f.requests, f.tickets)
	}
}

func TestRetryMergedChildIssueCloseAfterRestart(t *testing.T) {
	ctx := t.Context()
	cfg := config.Config{StateDir: t.TempDir(), Policy: config.Policy{Target: "main"}}
	closeErr := errors.New("child issue close unavailable")
	f := &familyForge{
		forgeFixture: forgeFixture{project: issues.Project{ID: 9, Name: "g/p", Policy: cfg.Policy}},
		tickets:      map[int64]issues.Ticket{2: {ID: 2, State: "opened"}},
		requests:     map[int64]issues.MR{17: {ID: 17, Source: "gomlin/issue-2", Target: "gomlin/plan-1", State: "merged"}},
		closeErr:     closeErr,
	}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	run := model.Run{TicketKey: "9/2", ProjectID: 9, IssueID: 2, Family: 1, MergeRequest: 17, Status: Running, Policy: "{}", Rounds: 1}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	if err := e.cycle(ctx); !errors.Is(err, closeErr) {
		t.Fatalf("first poll error = %v, want %v", err, closeErr)
	}
	if f.tickets[2].State != "opened" || !slices.Equal(f.closeAttempts, []int64{2}) {
		t.Fatalf("after failure: issue = %+v, close attempts = %v", f.tickets[2], f.closeAttempts)
	}
	saved, err := e.Overview(ctx)
	if err != nil || len(saved.Jobs) != 1 || saved.Jobs[0].Status != Merged {
		t.Fatalf("before restart: overview = %+v, %v", saved, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	e, err = New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	v, err := e.Overview(ctx)
	if err != nil || len(v.Jobs) != 1 || v.Jobs[0].Status != Merged || v.Jobs[0].Rounds != 1 || len(v.Jobs[0].Sessions) != 0 {
		t.Fatalf("overview = %+v, %v", v, err)
	}
	if f.tickets[2].State != "closed" || !slices.Equal(f.closeAttempts, []int64{2, 2}) || len(f.merges) != 0 {
		t.Fatalf("after retry: issue = %+v, close attempts = %v, merges = %v", f.tickets[2], f.closeAttempts, f.merges)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := f.tickets[2]
	reopened.State = "opened"
	f.tickets[2] = reopened
	db, err = model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	e, err = New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
	}
	if f.tickets[2].State != "opened" || !slices.Equal(f.closeAttempts, []int64{2, 2}) {
		t.Fatalf("reopened issue = %+v, close attempts = %v", f.tickets[2], f.closeAttempts)
	}
}

type legacyChildForge struct {
	*familyForge
	reopened     bool
	historyReads int
}

func (f *legacyChildForge) ChildIssueReopened(_ context.Context, project, issue, mr int64) (bool, error) {
	f.historyReads++
	if project != 9 || issue != 2 || mr != 17 {
		return false, fmt.Errorf("unexpected child identity %d/%d (!%d)", project, issue, mr)
	}
	return f.reopened, nil
}

func TestUpgradeMergedChildIssueClose(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reopened     bool
		wantState    string
		wantAttempts []int64
	}{
		{name: "failed close", wantState: "closed", wantAttempts: []int64{2, 2}},
		{name: "deliberate reopen", reopened: true, wantState: "opened", wantAttempts: []int64{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := config.Config{StateDir: t.TempDir(), Policy: config.Policy{Target: "main"}}
			legacy, err := sql.Open("sqlite3", filepath.Join(cfg.StateDir, "runs.db"))
			if err != nil {
				t.Fatal(err)
			}
			// The previous release persisted the merge before attempting the close.
			_, err = legacy.ExecContext(ctx, `
				CREATE TABLE runs (
					id integer PRIMARY KEY, ticket_key text NOT NULL UNIQUE,
					project_id integer NOT NULL, issue_id integer NOT NULL,
					title text NOT NULL, status text NOT NULL, position integer NOT NULL,
					rounds integer NOT NULL, policy text NOT NULL, detail text NOT NULL,
					feedback text NOT NULL, merge_request integer NOT NULL,
					family integer NOT NULL, children text NOT NULL, note_cursor integer NOT NULL,
					usage text NOT NULL, base text NOT NULL, head text NOT NULL
				);
				INSERT INTO runs VALUES (1, '9/2', 9, 2, 'Child', ?, 0, 1,
					'{}', 'mr/17', '', 17, 1, '', 0, '', '', '');
			`, Merged)
			if err != nil {
				t.Fatal(err)
			}
			if err := legacy.Close(); err != nil {
				t.Fatal(err)
			}
			f := &legacyChildForge{
				familyForge: &familyForge{
					forgeFixture:  forgeFixture{project: issues.Project{ID: 9, Name: "g/p", Policy: cfg.Policy}},
					tickets:       map[int64]issues.Ticket{2: {ID: 2, State: "opened"}},
					closeAttempts: []int64{2},
				},
				reopened: tc.reopened,
			}
			for range 2 {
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
				}
				view, err := e.Overview(ctx)
				if err != nil || len(view.Jobs) != 1 || view.Jobs[0].Status != Merged || view.Jobs[0].Rounds != 1 || len(view.Jobs[0].Sessions) != 0 {
					t.Fatalf("overview = %+v, %v", view, err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if f.tickets[2].State != tc.wantState || !slices.Equal(f.closeAttempts, tc.wantAttempts) || f.historyReads != 1 {
				t.Fatalf("issue state = %s, close attempts = %v, history reads = %d", f.tickets[2].State, f.closeAttempts, f.historyReads)
			}
		})
	}
}
