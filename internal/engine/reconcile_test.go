package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/pricing"
)

type reconciliationForge struct {
	forgeFixture
	mrErr, issueErr, draftErr error
}

func (f *reconciliationForge) SetMRDraft(ctx context.Context, pid int64, mr issues.MR, draft bool) error {
	if f.draftErr != nil {
		return f.draftErr
	}
	return f.forgeFixture.SetMRDraft(ctx, pid, mr, draft)
}

func (f *reconciliationForge) GetMR(context.Context, int64, int64) (issues.MR, error) {
	return f.mr, f.mrErr
}

func (f *reconciliationForge) Ticket(ctx context.Context, pid, id int64) (issues.Ticket, error) {
	if f.issueErr != nil {
		return issues.Ticket{}, f.issueErr
	}
	return f.forgeFixture.Ticket(ctx, pid, id)
}

func TestReconcileMissingTrackedItems(t *testing.T) {
	missing := issues.ErrNotFound
	denied := errors.New("provider denied access")
	for _, tc := range []struct {
		name, issue, mr, want                      string
		firstIssueErr, firstMRErr, issueErr, mrErr error
	}{
		{name: "missing issue and closed MR", mr: "closed", issueErr: missing, want: "issue unavailable"},
		{name: "both missing", mr: "opened", issueErr: missing, mrErr: missing, want: "issue unavailable"},
		{name: "missing issue without linked MR", issueErr: missing, want: "issue unavailable"},
		{name: "missing MR and closed issue", mr: "opened", mrErr: missing, issue: "closed", want: Closed},
		{name: "missing MR and open issue", mr: "opened", mrErr: missing, issue: "opened", want: "merge request unavailable"},
		{name: "missing issue after child merge", mr: "merged", issueErr: missing, want: Merged},
		{name: "retry issue timeout", mr: "opened", mrErr: missing, firstIssueErr: context.DeadlineExceeded, issue: "closed", want: Closed},
		{name: "retry MR server failure", mr: "closed", firstMRErr: errors.New("provider server failure"), issueErr: missing, want: "issue unavailable"},
		{name: "retry issue access denial", mr: "merged", firstIssueErr: denied, issue: "closed", want: Closed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := config.Config{StateDir: t.TempDir(), PollSeconds: 1, Policy: config.Policy{Target: "main"}}
			f := &reconciliationForge{forgeFixture: forgeFixture{
				project: issues.Project{ID: 45, Policy: cfg.Policy},
				issue:   issues.Ticket{ID: 74, State: tc.issue},
				mr:      issues.MR{ID: 86, State: tc.mr, Target: "gomlin/plan-10"},
			}}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			run := model.Run{TicketKey: "45/74", ProjectID: 45, IssueID: 74, Status: Waiting, Detail: "saved question",
				Policy: `{"policy":{"target":"main"}}`, Usage: `[{"session_id":"saved","role":"dev","usage":{"total_tokens":18,"cost":0.25,"currency":"USD"}}]`}
			if tc.mr != "" {
				run.MergeRequest = 86
			}
			if tc.want == Merged {
				run.Family = 10
			}
			if tc.firstIssueErr == denied {
				f.mr.Target = "wrong-target"
			}
			if err := run.Create(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			waitFor := func(e *Engine, matches func(Overview) bool) Overview {
				t.Helper()
				deadline := time.After(5 * time.Second)
				for {
					v, err := e.Overview(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if matches(v) {
						return v
					}
					select {
					case <-deadline:
						t.Fatalf("reconciliation did not finish: %+v", v)
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			for restart := range 2 {
				if restart > 0 {
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
					db, err = model.Open(ctx, cfg.StateDir)
					if err != nil {
						t.Fatal(err)
					}
				}
				func() {
					serverCtx, cancel := context.WithCancel(ctx)
					defer cancel()
					e, err := New(serverCtx, cfg, f, db)
					if err != nil {
						t.Fatal(err)
					}
					e.prices = nil
					retrying := restart == 0 && (tc.firstIssueErr != nil || tc.firstMRErr != nil)
					f.issueErr, f.mrErr = tc.issueErr, tc.mrErr
					if retrying {
						f.issueErr, f.mrErr = tc.firstIssueErr, tc.firstMRErr
					}
					e.Start()
					defer func() { cancel(); e.Wait() }()
					if retrying {
						v := waitFor(e, func(v Overview) bool { return strings.Contains(v.Error, "sync ticket 45/74:") })
						if len(v.Jobs) != 1 || v.Jobs[0].Status != Waiting || v.Jobs[0].Detail != run.Detail || v.ReservedRunners != 1 {
							t.Fatalf("failed lookup changed ticket: %+v", v)
						}
						e.turn.Lock()
						f.issueErr, f.mrErr = tc.issueErr, tc.mrErr
						e.turn.Unlock()
						e.Wake()
					}
					v := waitFor(e, func(v Overview) bool {
						return len(v.Jobs) == 1 && v.Jobs[0].Status == tc.want && v.Error == ""
					})
					j := v.Jobs[0]
					if v.ReservedRunners != 0 || v.Workers != 0 || j.InHistory() != (tc.want != "merge request unavailable") ||
						(j.InHistory() && j.NeedsAttention()) || len(j.Sessions) != 1 || j.Sessions[0].SessionID != "saved" ||
						j.Cost.Tokens != 18 || j.Cost.Amounts["USD"] != 0.25 {
						t.Fatalf("overview = %+v", v)
					}
					// Confirm a subsequent poll accepts the saved outcome without a sync error.
					if err := e.cycle(ctx); err != nil {
						t.Fatal(err)
					}
				}()
			}
		})
	}
}

func TestReconcileMissingIssueRestoresDraft(t *testing.T) {
	ctx := t.Context()
	cfg := config.Config{StateDir: t.TempDir()}
	f := &reconciliationForge{
		forgeFixture: forgeFixture{
			project: issues.Project{ID: 45},
			mr:      issues.MR{ID: 86, State: "opened", Source: "gomlin/issue-74", Target: "main", Head: "candidate"},
		},
		issueErr: issues.ErrNotFound,
		draftErr: errDraftUnavailable,
	}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	run := model.Run{TicketKey: "45/74", ProjectID: 45, IssueID: 74, Status: Ready, MergeRequest: 86,
		Head: "candidate", Base: "candidate", Policy: `{"policy":{"target":"main"}}`}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	if err := e.cycle(ctx); !errors.Is(err, errDraftUnavailable) || f.mr.Draft {
		t.Fatalf("first poll: Draft = %v, error = %v", f.mr.Draft, err)
	}
	checkBlocked := func() {
		t.Helper()
		v, err := e.Overview(ctx)
		if err != nil || len(v.Jobs) != 1 || v.Jobs[0].Status != Blocked ||
			v.Jobs[0].Detail != "Issue unavailable while its merge request is open" || v.Workers != 0 {
			t.Fatalf("overview = %+v, %v", v, err)
		}
	}
	checkBlocked()
	f.draftErr = nil
	if err := e.cycle(ctx); err != nil || !f.mr.Draft {
		t.Fatalf("retry poll: Draft = %v, error = %v", f.mr.Draft, err)
	}
	checkBlocked()
}

func TestReconcileTrackedTicket(t *testing.T) {
	for _, tc := range []struct {
		name, issueState, mrState, target, head, wantStatus, detail string
		failFirst                                                   bool
	}{
		{"blocked reviewer with changed merge head", "opened", "merged", "main", "a1b8ecc", Merged, "", false},
		{"squash merge", "closed", "merged", "main", "old-candidate", Merged, "", false},
		{"closed issue with no MR", "closed", "", "", "", "closed", "", false},
		{"closed issue with different target", "closed", "merged", "release", "merged-head", Closed, "The merge request merged into release instead of main", false},
		{"open issue with different target", "opened", "merged", "release", "merged-head", Blocked, "The merge request merged into release instead of main", false},
		{"open MR targeting another branch", "opened", "opened", "release", "old-candidate", Blocked, "expected gomlin/issue-74 → main", false},
		{"already blocked with an open ready MR", "opened", "opened", "main", "old-candidate", Blocked, "review blocked", false},
		{"open issue with unmerged MR", "opened", "closed", "main", "old-candidate", Blocked, "MR !86 is closed", false},
		{"retry denied MR lookup before classifying closed issue", "closed", "merged", "main", "a1b8ecc", Merged, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := config.Config{StateDir: t.TempDir(), Policy: config.Policy{Target: "main", Workflow: []string{"developer", "reviewer"}}}
			f := &reconciliationForge{forgeFixture: forgeFixture{
				project: issues.Project{ID: 45, Name: "gomnium/gomlin", Policy: cfg.Policy,
					IssueURLPrefix: "https://example.test/issues/", MRURLPrefix: "https://example.test/default-mr/"},
				issue: issues.Ticket{ID: 74, State: tc.issueState},
				mr:    issues.MR{ID: 86, Source: "gomlin/issue-74", Target: tc.target, Head: tc.head, State: tc.mrState, URL: "https://example.test/mr/86"},
			}}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			e, err := New(ctx, cfg, f, db)
			if err != nil {
				t.Fatal(err)
			}
			snap, err := json.Marshal(Snapshot{Project: f.project.Name, Policy: cfg.Policy})
			if err != nil {
				t.Fatal(err)
			}
			ledger := make([]pricing.Entry, 18)
			tokens, cost := int64(18), 0.25
			for i := range ledger {
				ledger[i] = pricing.Entry{Role: "reviewer", SessionID: fmt.Sprintf("review-%d", i), DurationMS: int64(i + 1),
					Usage: pricing.Usage{TotalTokens: &tokens, Cost: &cost, Currency: "USD"}}
			}
			usage, err := json.Marshal(ledger)
			if err != nil {
				t.Fatal(err)
			}
			run := model.Run{TicketKey: "45/74", ProjectID: 45, IssueID: 74, Status: Blocked,
				Policy: string(snap), Position: 1, Head: "old-candidate", Base: "old-candidate",
				Rounds: 3, Usage: string(usage), Detail: "review blocked"}
			if tc.mrState != "" {
				run.MergeRequest = 86
			}
			if err := run.Create(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			if tc.failFirst {
				f.mrErr = errors.New("provider denied access")
				if err := e.cycle(ctx); !errors.Is(err, f.mrErr) {
					t.Fatalf("lookup error = %v", err)
				}
				rows, err := db.QueryRun().All(ctx)
				if err != nil || len(rows) != 1 || rows[0].Status != Blocked || rows[0].Detail != run.Detail {
					t.Fatalf("failed lookup changed ticket: %+v, %v", rows, err)
				}
				f.mrErr = nil
			}
			for range 2 {
				if err := e.cycle(ctx); err != nil {
					t.Fatal(err)
				}
				e.Wait()
				v, err := e.Overview(ctx)
				if err != nil || len(v.Jobs) != 1 {
					t.Fatalf("overview = %+v, %v", v, err)
				}
				j := v.Jobs[0]
				if (tc.mrState == "opened") != f.mr.Draft {
					t.Fatalf("Draft state = %v for MR state %q", f.mr.Draft, tc.mrState)
				}
				if j.ID != run.ID || j.Status != tc.wantStatus || j.Rounds != 3 || len(j.Sessions) != 18 || !strings.Contains(j.Detail, tc.detail) {
					t.Fatalf("job %d has status %q, detail %q, %d repair rounds and %d sessions", j.ID, j.Status, j.Detail, j.Rounds, len(j.Sessions))
				}
				if j.IssueURL != "https://example.test/issues/74" {
					t.Fatalf("overview issue URL = %q", j.IssueURL)
				}
				if run.MergeRequest != 0 && j.MRURL != f.mr.URL {
					t.Fatalf("missing recorded merge request URL: %q", j.MRURL)
				}
				terminal := tc.wantStatus == Merged || tc.wantStatus == Closed
				if j.InHistory() != terminal || j.NeedsAttention() == terminal || j.Cost.Tokens != 324 || j.Cost.Amounts["USD"] != 4.50 {
					t.Fatalf("history = %v, attention = %v, usage = %+v", j.InHistory(), j.NeedsAttention(), j.Cost)
				}
				rows, err := db.QueryRun().All(ctx)
				if err != nil || len(rows) != 1 || rows[0].Head != run.Head || rows[0].Base != run.Base || rows[0].Usage != run.Usage {
					t.Fatalf("run identity or history changed: %+v, %v", rows, err)
				}
			}
		})
	}
}

type closingForge struct {
	*familyForge
	closed atomic.Bool
}

func (f *closingForge) Ticket(ctx context.Context, pid, id int64) (issues.Ticket, error) {
	ticket, err := f.familyForge.Ticket(ctx, pid, id)
	if f.closed.Load() {
		ticket.State = "closed"
	}
	return ticket, err
}

func TestServerPollClosesTicketDuringActiveStep(t *testing.T) {
	for _, tc := range []struct {
		name, marker string
		duringPush   bool
		wantDecision string
	}{
		{"skip push", " answer-fixture", false, "done"},
		{"skip handoff", "", false, "needs_input"},
		{"skip repair", " review-changes-fixture", false, "changes"},
		{"poll during an in-flight push and skip MR creation", " answer-fixture", true, "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cfg, base := repairFixture(t, []string{"dev"}, 3)
			cfg.PollSeconds = 1
			base.tickets[1] = issues.Ticket{ID: 1, State: "opened", Body: "closing-turn-fixture" + tc.marker, Labels: []string{issues.Ready}}
			base.tickets[2] = issues.Ticket{ID: 2, State: "opened"}
			f := &closingForge{familyForge: base}
			db, err := model.Open(ctx, cfg.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			blocked := model.Run{TicketKey: "5/2", ProjectID: 5, IssueID: 2, Status: Blocked, Rounds: 2}
			if err := blocked.Create(ctx, db.Client); err != nil {
				t.Fatal(err)
			}
			e, err := New(ctx, cfg, f, db)
			if err != nil {
				t.Fatal(err)
			}
			e.prices = nil // The fixture uses only local services.
			e.Start()
			defer func() { cancel(); e.Wait() }()

			waitFor := func(condition func() bool) {
				t.Helper()
				for !condition() {
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			dir := e.workspace(&model.Run{ProjectID: 5, IssueID: 1})
			hasFile := func(name string) bool {
				_, err := os.Stat(filepath.Join(dir, name))
				return err == nil
			}
			writeFile := func(name, content string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(func() bool { return hasFile("turn-started") })
			finish := "finish-turn"
			if tc.duringPush {
				writeFile(".git/hooks/pre-push", `#!/bin/sh
touch push-started
while [ ! -e finish-push ]; do
  sleep 0.02
done
`, 0700)
				writeFile(finish, "", 0600)
				waitFor(func() bool { return hasFile("push-started") })
				finish = "finish-push"
			}
			f.closed.Store(true)
			waitFor(func() bool {
				e.turn.Lock()
				defer e.turn.Unlock()
				return len(e.pendingOutcomes) == 1
			})
			before, err := e.Overview(ctx)
			if err != nil || len(before.Jobs) != 2 || before.Jobs[0].Status != Running || (before.Jobs[0].Live != nil) == tc.duringPush || before.Jobs[1].Status != Closed {
				t.Fatalf("while worker is active: %+v, %v", before, err)
			}
			writeFile(finish, "", 0600)
			waitFor(func() bool {
				v, err := e.Overview(ctx)
				return err == nil && v.Jobs[0].InHistory()
			})
			// Run another scan to check that the completed ticket cannot restart.
			if err := e.cycle(ctx); err != nil {
				t.Fatal(err)
			}
			v, err := e.Overview(ctx)
			if err != nil || len(v.Jobs) != 2 || v.Active != 0 || v.Workers != 0 || v.Error != "" {
				t.Fatalf("after worker finished: %+v, %v", v, err)
			}
			j := v.Jobs[0]
			if j.Status != Closed || j.NeedsAttention() || j.Rounds != 0 || j.Stage != "dev" || j.MR != 0 || len(j.Sessions) != 1 || j.Usage.Input != 12 || j.Usage.Output != 6 {
				t.Fatalf("active session was not saved without advancing workflow: %+v", j)
			}
			if got := j.Sessions[0].Decision; got != tc.wantDecision {
				t.Fatalf("saved session decision = %q, want %q", got, tc.wantDecision)
			}
			e.turn.Lock()
			notes, requests := f.note.ID, len(f.requests)
			e.turn.Unlock()
			if notes != 0 || requests != 0 {
				t.Fatalf("workflow published %d notes and %d MRs after closure", notes, requests)
			}
			branches, err := command(ctx, base.project.Clone, "git", "branch", "--list", "gomlin/issue-1")
			if err != nil || (branches != "") != tc.duringPush {
				t.Fatalf("published branch = %q, %v", branches, err)
			}
		})
	}
}

func TestWrongTargetMergeReleasesReservedCapacity(t *testing.T) {
	ctx := t.Context()
	cfg, f := repairFixture(t, []string{"dev"}, 2)
	f.tickets[1] = issues.Ticket{ID: 1, State: "opened"}
	f.tickets[2] = issues.Ticket{ID: 2, State: "opened", Labels: []string{issues.Ready}}
	f.requests[86] = issues.MR{ID: 86, State: "merged", Target: "release"}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := json.Marshal(Snapshot{Policy: cfg.Policy})
	if err != nil {
		t.Fatal(err)
	}
	run := model.Run{TicketKey: "5/1", ProjectID: 5, IssueID: 1, Status: Running, MergeRequest: 86, Policy: string(snap), Rounds: 1}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	if err := e.cycle(ctx); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	v, err := e.Overview(ctx)
	if err != nil || len(v.Jobs) != 2 || v.Error != "" {
		t.Fatalf("overview = %+v, %v", v, err)
	}
	mismatch := v.Jobs[1]
	if mismatch.InHistory() || mismatch.Status != Blocked || mismatch.Rounds != 1 || mismatch.Detail != "The merge request merged into release instead of main" {
		t.Fatalf("wrong target ticket = %+v", mismatch)
	}
	if j := v.Jobs[0]; j.Issue != 2 || j.Status != Waiting || len(j.Sessions) != 1 {
		t.Fatalf("next ticket did not take the released slot: %+v", j)
	}
}

func TestReconciliationRetriesTerminalWriteWithWorkerLedger(t *testing.T) {
	ctx := t.Context()
	cfg := config.Config{StateDir: t.TempDir()}
	f := &forgeFixture{project: issues.Project{ID: 5}, issue: issues.Ticket{ID: 1, State: "closed"}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	run := model.Run{TicketKey: "5/1", ProjectID: 5, IssueID: 1, Status: Running}
	if err := run.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	run.Usage = `[{"session_id":"final-turn","role":"dev"}]`
	cancelled, stop := context.WithCancel(ctx)
	stop()
	e.turn.Lock()
	err = e.applyOutcome(cancelled, &run, providerOutcome{status: Closed})
	e.turn.Unlock()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("first write error = %v", err)
	}
	if err := e.cycle(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := e.Overview(ctx)
	if err != nil || len(v.Jobs) != 1 || v.Jobs[0].Status != Closed || len(v.Jobs[0].Sessions) != 1 || v.Jobs[0].Sessions[0].SessionID != "final-turn" {
		t.Fatalf("retry lost terminal state or session: %+v, %v", v, err)
	}
}
