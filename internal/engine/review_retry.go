package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomnium/orm"
)

var legacyReviewFailure = regexp.MustCompile(`^Agent reply had no valid workflow decision: finding "[A-Za-z0-9_-]+" (cites unknown criterion -?[0-9]+|already exists)$`)

var legacyInvalidCheck = regexp.MustCompile(`^Agent reply had no valid workflow decision: invalid or repeated response for finding "(?:[^"\\]|\\.)*"$`)

const retryReviewFailed = "Could not retry review: "

func retryableReview(r *model.Run, s Snapshot) bool {
	return r.Position >= 0 && r.Position < len(s.Policy.Workflow) &&
		s.Policy.Roles[s.Policy.Workflow[r.Position]].Kind == "reviewer" &&
		(strings.HasPrefix(r.Detail, rejectedCorrection) || strings.HasPrefix(r.Detail, retryReviewFailed) || legacyReviewFailure.MatchString(r.Detail) || legacyInvalidCheck.MatchString(r.Detail))
}

// RetryReview reschedules the blocked reviewer stage with the existing candidate
// and checkpoint. The scheduler applies its normal capacity limits.
func (e *Engine) RetryReview(ctx context.Context, id int) error {
	e.turn.Lock()
	defer e.turn.Unlock()
	rows, err := e.Store.QueryRun().Where(orm.Eq("ID", id)).All(ctx)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errors.New("unknown job")
	}
	r := &rows[0]
	var s Snapshot
	if r.Status != Blocked || json.Unmarshal([]byte(r.Policy), &s) != nil || !retryableReview(r, s) {
		return errors.New("ticket has no review awaiting retry")
	}
	e.mu.RLock()
	_, busy := e.busy[r.ID]
	e.mu.RUnlock()
	if busy {
		return errors.New("review is still finishing")
	}
	if _, err = e.Project(int64(r.ProjectID)); err != nil {
		return err
	}
	ticket, err := e.Forge.Ticket(ctx, int64(r.ProjectID), int64(r.IssueID))
	if err != nil {
		return err
	}
	if ticket.State != "opened" {
		return errors.New("ticket is no longer open")
	}
	if err = e.confirmReviewCandidate(ctx, r, s, ticketBranch(*r)); err != nil {
		return fmt.Errorf("%s%w", retryReviewFailed, err)
	}
	r.Status = Queued
	if err = r.Update(ctx, e.Store.Client); err != nil {
		return err
	}
	e.Wake()
	return nil
}

func (e *Engine) confirmReviewCandidate(ctx context.Context, r *model.Run, s Snapshot, branch string) error {
	if r.Head == "" || r.MergeRequest == 0 {
		return errors.New("no published candidate was recorded")
	}
	if err := e.checkReviewHead(ctx, r); err != nil {
		return fmt.Errorf("saved checkout: %w", err)
	}
	name, err := command(ctx, e.workspace(r), "git", "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return fmt.Errorf("saved checkout branch: %w", err)
	}
	if name != branch {
		return errors.New("saved checkout is on another branch")
	}
	m, err := e.Forge.GetMR(ctx, int64(r.ProjectID), int64(r.MergeRequest))
	if err != nil {
		return fmt.Errorf("read candidate merge request: %w", err)
	}
	if m.State != "opened" || m.Head != r.Head || m.Source != branch || m.Target != ticketTarget(*r, s) {
		return errors.New("merge request no longer matches the recorded candidate")
	}
	return nil
}
