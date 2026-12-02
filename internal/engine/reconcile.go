package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

// A verified ticket awaiting provider confirmation does not reserve a runner.
const confirmingReady = "confirming merge request readiness"

type providerOutcome struct {
	status string
	detail string
	mrURL  string
	usage  string // retained after a failed write
}

// reconcile checks tracked tickets before discovery acts on operator labels
// and before scheduling uses the remaining capacity.
func (e *Engine) reconcile(ctx context.Context, rows []model.Run) (map[int]issues.Ticket, map[int]bool, error) {
	var problems []error
	skip := map[int]bool{}
	tickets := map[int]issues.Ticket{}
	for i := range rows {
		r := &rows[i]
		if r.Status == Merged {
			problems = append(problems, e.closeMergedChild(ctx, r))
			continue
		}
		if r.Status == Closed || r.Status == IssueUnavailable {
			continue
		}
		outcome := e.pendingOutcomes[r.ID]
		if outcome.status == "" && outcome.usage == "" {
			ticket, observed, err := e.observe(ctx, r)
			if err != nil {
				skip[r.ID] = true
				problems = append(problems, fmt.Errorf("sync ticket %s: %w", r.TicketKey, err))
				if observed.status == "" {
					continue
				}
			}
			tickets[r.ID], outcome = ticket, observed
			if outcome.mrURL != "" && r.MergeRequestURL == "" {
				// Update only the URL, including when a worker owns the run.
				r.MergeRequestURL = outcome.mrURL
				if err := r.Update(ctx, e.Store.Client, "MergeRequestURL"); err != nil {
					problems = append(problems, err)
				}
			}
		}
		if outcome.status == "" && outcome.detail == "" {
			delete(e.pendingOutcomes, r.ID)
			continue
		}
		skip[r.ID] = true
		e.mu.RLock()
		_, busy := e.busy[r.ID]
		e.mu.RUnlock()
		if busy {
			e.pendingOutcomes[r.ID] = outcome
		} else if (outcome.status != "" && outcome.status != r.Status) || outcome.usage != "" || held(r.Status) || r.Detail != outcome.detail {
			if err := e.applyOutcome(ctx, r, outcome); err != nil {
				problems = append(problems, err)
			} else if r.Status == Merged {
				problems = append(problems, e.closeMergedChild(ctx, r))
			}
		}
	}
	return tickets, skip, errors.Join(problems...)
}

// A pending child issue close survives restarts with the merged outcome.
func (e *Engine) closeMergedChild(ctx context.Context, r *model.Run) error {
	if r.ChildCloseComplete || r.Family == 0 || r.MergeRequest == 0 {
		return nil
	}
	pid, iid := int64(r.ProjectID), int64(r.IssueID)
	ticket, err := e.Forge.Ticket(ctx, pid, iid)
	if err != nil && !errors.Is(err, issues.ErrNotFound) {
		return fmt.Errorf("check merged child %s: %w", r.TicketKey, err)
	}
	if err == nil && ticket.State != "closed" {
		var reopened bool
		if !r.ChildClosePending {
			// Older runs could record a merge without recording its issue close.
			reopened, err = e.Forge.ChildIssueReopened(ctx, pid, iid, int64(r.MergeRequest))
			if err != nil {
				return fmt.Errorf("check reopening of merged child %s: %w", r.TicketKey, err)
			}
		}
		if !reopened {
			if err := e.Forge.CloseTicket(ctx, pid, iid); err != nil && !errors.Is(err, issues.ErrNotFound) {
				return fmt.Errorf("close merged child %s: %w", r.TicketKey, err)
			}
		}
	}
	r.ChildClosePending = false
	r.ChildCloseComplete = true
	return r.Update(ctx, e.Store.Client)
}

// observe uses the identity of the linked MR and its intended target. Candidate
// and base checks still govern verification and merges initiated by Gomlin.
func (e *Engine) observe(ctx context.Context, r *model.Run) (issues.Ticket, providerOutcome, error) {
	pid, iid := int64(r.ProjectID), int64(r.IssueID)
	var outcome providerOutcome
	var mr issues.MR
	var snap Snapshot
	var mrMissing bool
	if r.MergeRequest > 0 {
		var err error
		mr, err = e.Forge.GetMR(ctx, pid, int64(r.MergeRequest))
		mrMissing = errors.Is(err, issues.ErrNotFound)
		if err != nil && !mrMissing {
			return issues.Ticket{}, outcome, err
		}
		if mrMissing {
			mr = issues.MR{}
		}
		outcome.mrURL = mr.URL
		if mr.State == "merged" || mr.State == "opened" {
			if err := json.Unmarshal([]byte(r.Policy), &snap); err != nil {
				return issues.Ticket{}, outcome, err
			}
			target := ticketTarget(*r, snap)
			if mr.State == "merged" {
				if target != "" && mr.Target == target {
					return issues.Ticket{}, providerOutcome{status: Merged, detail: mr.URL, mrURL: mr.URL}, nil
				}
				outcome = providerOutcome{status: Blocked, detail: fmt.Sprintf("The merge request merged into %s instead of %s", mr.Target, target), mrURL: mr.URL}
			}
		}
	}
	ticket, err := e.Forge.Ticket(ctx, pid, iid)
	if errors.Is(err, issues.ErrNotFound) {
		switch {
		case mr.State == "opened":
			outcome.status = Blocked
			outcome.detail = "Issue unavailable while its merge request is open"
			return issues.Ticket{}, outcome, e.draftAndRemoveReadyLabel(ctx, r, mr, false)
		case outcome.status == "":
			outcome.status = IssueUnavailable
		}
		return issues.Ticket{}, outcome, nil
	}
	if err != nil {
		return issues.Ticket{}, providerOutcome{}, err
	}
	if ticket.State == "closed" {
		outcome.status = Closed
		if outcome.detail == "" {
			outcome.detail = ticket.URL
		}
	}
	if outcome.status == "" {
		switch {
		case mrMissing:
			outcome.status = mrUnavailable
			outcome.detail = fmt.Sprintf("MR !%d is unavailable", r.MergeRequest)
		case mr.State == "closed":
			outcome = closedMR(mr)
		}
	}
	if mr.State != "opened" || outcome.status != "" {
		return ticket, outcome, nil
	}

	branch, target := ticketBranch(*r), ticketTarget(*r, snap)
	if mr.Source != branch || mr.Target != target {
		outcome = mismatchedMR(mr, branch, target)
		return ticket, outcome, e.draftAndRemoveReadyLabel(ctx, r, mr, slices.Contains(ticket.Labels, issues.ReadyToMerge))
	}
	// An actionable change request takes precedence over rechecking the
	// candidate. Save the feedback and withdraw readiness before the provider write.
	if (r.Status == Ready || r.Status == confirmingReady) && slices.Contains(ticket.Labels, issues.Changes) {
		notes, err := e.Forge.NotesFor(ctx, pid, iid)
		if err != nil {
			return ticket, outcome, err
		}
		if note := latestOperatorNote(notes, r.NoteCursor); note.ID != 0 {
			if err := e.queueChanges(ctx, r, note); err != nil {
				return ticket, outcome, err
			}
			return ticket, outcome, e.restoreDraft(ctx, r, snap, mr, slices.Contains(ticket.Labels, issues.ReadyToMerge))
		}
	}
	// Promotion follows all checks. Leave that candidate to the worker
	// while its provider writes are in flight.
	if head := e.promoting[r.ID]; head == "" || head != mr.Head {
		if (r.Status == Ready || r.Status == confirmingReady) && r.Head != "" && r.Head == r.Base && r.Head == mr.Head {
			if r.Status == Ready && !mr.Draft {
				return ticket, outcome, nil
			}
			outcome, err := e.confirmReady(ctx, r, snap, mr, slices.Contains(ticket.Labels, issues.ReadyToMerge))
			return ticket, outcome, err
		}
		err = e.restoreDraft(ctx, r, snap, mr, slices.Contains(ticket.Labels, issues.ReadyToMerge))
		if authRequired(err) {
			err = errors.Join(err, e.recordDraftLogin(ctx, r, err))
		}
	}
	if err == nil && r.Status == mrUnavailable {
		outcome.status = Blocked
		outcome.detail = fmt.Sprintf("MR !%d is available again. Request changes to resume the workflow.", mr.ID)
	}
	return ticket, outcome, err
}

func (e *Engine) recordDraftLogin(ctx context.Context, r *model.Run, err error) error {
	switch r.Status {
	case Running, publishing, publishingAuth, Auth:
	default:
		return nil
	}
	e.mu.RLock()
	_, busy := e.busy[r.ID]
	e.mu.RUnlock()
	if busy {
		return nil
	}
	r.Status = authStatus(r.Status)
	r.Detail = err.Error()
	return r.Update(ctx, e.Store.Client)
}

func closedMR(mr issues.MR) providerOutcome {
	return providerOutcome{status: Blocked, detail: fmt.Sprintf("MR !%d is closed", mr.ID), mrURL: mr.URL}
}

func mismatchedMR(mr issues.MR, branch, target string) providerOutcome {
	return providerOutcome{status: Blocked, detail: fmt.Sprintf("MR !%d has branches %s → %s, expected %s → %s", mr.ID, mr.Source, mr.Target, branch, target), mrURL: mr.URL}
}

func ticketBranch(r model.Run) string {
	if r.Children != "" {
		return fmt.Sprintf("gomlin/plan-%d", r.IssueID)
	}
	return fmt.Sprintf("gomlin/issue-%d", r.IssueID)
}

func recheckPosition(s Snapshot) int {
	dev, ok := s.Policy.Developer()
	if ok {
		return s.Policy.Index(dev) + 1
	}
	return 0
}

func (e *Engine) restoreDraft(ctx context.Context, r *model.Run, s Snapshot, mr issues.MR, hasReadyLabel bool) error {
	if r.Status == Ready || r.Status == confirmingReady {
		r.Position = recheckPosition(s)
		r.Status = Queued
		r.Detail = "Rechecking merge request readiness."
		if err := r.Update(ctx, e.Store.Client); err != nil {
			return err
		}
	}
	return e.draftAndRemoveReadyLabel(ctx, r, mr, hasReadyLabel)
}

func (e *Engine) draftAndRemoveReadyLabel(ctx context.Context, r *model.Run, mr issues.MR, hasReadyLabel bool) error {
	var draftErr error
	if !mr.Draft {
		draftErr = e.Forge.SetMRDraft(ctx, int64(r.ProjectID), mr, true)
	}
	return errors.Join(draftErr, e.removeReadyLabel(ctx, r, hasReadyLabel))
}

func (e *Engine) confirmReady(ctx context.Context, r *model.Run, s Snapshot, mr issues.MR, hasReadyLabel bool) (providerOutcome, error) {
	var outcome providerOutcome
	if r.Status == Ready {
		r.Status = confirmingReady
		r.Detail = "Confirming merge request readiness."
		if err := r.Update(ctx, e.Store.Client); err != nil {
			return outcome, err
		}
	}
	pid, iid := int64(r.ProjectID), int64(r.IssueID)
	if slices.Contains(s.Policy.Workflow, "ci") {
		state, err := e.Forge.PipelineState(ctx, pid, mr.ID, r.Head)
		if err != nil {
			return outcome, errors.Join(err, e.draftAndRemoveReadyLabel(ctx, r, mr, hasReadyLabel))
		}
		switch state {
		case "success":
		case "failed", "canceled", "skipped":
			return outcome, e.restoreDraft(ctx, r, s, mr, hasReadyLabel)
		default:
			return outcome, e.draftAndRemoveReadyLabel(ctx, r, mr, hasReadyLabel)
		}
	}
	if mr.Draft {
		if err := e.Forge.SetMRDraft(ctx, pid, mr, false); err != nil {
			return outcome, errors.Join(err, e.removeReadyLabel(ctx, r, hasReadyLabel))
		}
	}
	if !hasReadyLabel {
		if err := e.Forge.Labels(ctx, pid, iid, issues.ReadyToMerge, []string{issues.Running, issues.Ready, issues.NeedsInput}); err != nil {
			return outcome, err
		}
	}
	// The MR may have changed while the issue label was being written.
	confirmed, err := e.Forge.GetMR(ctx, pid, mr.ID)
	if err != nil {
		return outcome, err
	}
	branch, target := ticketBranch(*r), ticketTarget(*r, s)
	switch {
	case confirmed.State == "merged" && confirmed.Target == target:
		return providerOutcome{status: Merged, detail: confirmed.URL, mrURL: confirmed.URL}, nil
	case confirmed.State == "closed":
		return closedMR(confirmed), e.removeReadyLabel(ctx, r, true)
	case confirmed.State != "opened":
		return mismatchedMR(confirmed, branch, target), e.removeReadyLabel(ctx, r, true)
	case confirmed.Source != branch || confirmed.Target != target:
		return mismatchedMR(confirmed, branch, target), e.draftAndRemoveReadyLabel(ctx, r, confirmed, true)
	case confirmed.Head != r.Head:
		return outcome, e.restoreDraft(ctx, r, s, confirmed, true)
	case confirmed.Draft:
		return outcome, errors.Join(fmt.Errorf("MR !%d returned to Draft", confirmed.ID), e.removeReadyLabel(ctx, r, true))
	}
	r.Status = Ready
	r.Detail = confirmed.URL
	r.MergeRequestURL = confirmed.URL
	return outcome, r.Update(ctx, e.Store.Client)
}

func (e *Engine) removeReadyLabel(ctx context.Context, r *model.Run, present bool) error {
	if !present {
		return nil
	}
	return e.Forge.Labels(ctx, int64(r.ProjectID), int64(r.IssueID), "", []string{issues.ReadyToMerge})
}

func ticketTarget(r model.Run, snap Snapshot) string {
	if r.Family > 0 {
		return fmt.Sprintf("gomlin/plan-%d", r.Family)
	}
	return snap.Policy.Target
}

// applyOutcome runs under turn. A busy worker owns the run until its next
// checkpoint, where its latest session ledger is saved with the outcome.
func (e *Engine) applyOutcome(ctx context.Context, r *model.Run, outcome providerOutcome) error {
	if outcome.status != "" {
		if outcome.status == Merged && r.Status != Merged && r.Family > 0 && r.MergeRequest > 0 {
			r.ChildClosePending = true
		}
		r.Status = outcome.status
	} else if held(r.Status) || r.Status == Ready {
		// A merge into another branch leaves the issue open. Pause its
		// workflow and release the slot reserved for the unusable MR.
		r.Status = Blocked
	}
	if outcome.usage != "" {
		r.Usage = outcome.usage
	}
	if outcome.mrURL != "" {
		r.MergeRequestURL = outcome.mrURL
	}
	r.Detail = outcome.detail
	if err := r.Update(ctx, e.Store.Client); err != nil {
		outcome.usage = r.Usage
		e.pendingOutcomes[r.ID] = outcome
		return err
	}
	delete(e.pendingOutcomes, r.ID)
	return nil
}
