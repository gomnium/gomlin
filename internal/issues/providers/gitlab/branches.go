package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/issues"
)

func (p *Provider) EnsureBranch(ctx context.Context, id int64, name, ref string) error {
	if !strings.HasPrefix(name, "gomlin/plan-") || name == ref {
		return errors.New("invalid integration branch")
	}
	_, err := p.client.Branch(ctx, id, name)
	if err == nil {
		return nil
	}
	if !IsNotFound(err) {
		return err
	}
	_, err = p.client.request(ctx, http.MethodPost, projectPath(id)+"/repository/branches", nil, map[string]string{"branch": name, "ref": ref}, nil)
	if err != nil {
		if _, check := p.client.Branch(ctx, id, name); check == nil {
			return nil
		}
	}
	return err
}
func (p *Provider) MergeChild(ctx context.Context, pid, id, parent int64, head, final string) (err error) {
	defer func() {
		if IsTransient(err) {
			err = fmt.Errorf("%w: %w", issues.ErrChildMergeRetry, err)
		}
	}()
	if parent < 1 || !fullObjectID(head) {
		return errors.New("child merge requires parent and exact candidate SHA")
	}
	target := fmt.Sprintf("gomlin/plan-%d", parent)
	project, err := p.client.Project(ctx, pid)
	if err != nil {
		return err
	}
	m, err := p.client.MergeRequest(ctx, pid, id)
	if err != nil {
		return err
	}
	if target == final || target == project.DefaultBranch || m.TargetBranch != target || m.SHA != head {
		return errors.New("child MR target or reviewed commit changed")
	}
	if m.State == "merged" {
		return nil
	}
	_, err = p.client.request(ctx, http.MethodPut, mrPath(pid, id)+"/merge", nil, map[string]string{"sha": head}, nil)
	return err
}
func (p *Provider) CloseTicket(ctx context.Context, pid, id int64) error {
	_, err := p.client.request(ctx, http.MethodPut, issuePath(pid, id), nil, map[string]string{"state_event": "close"}, nil)
	return err
}
func (p *Provider) Link(ctx context.Context, pid, root int64, children []int64) error {
	return p.client.LinkIssues(ctx, pid, root, children)
}

func (p *Provider) ReopenTicket(ctx context.Context, pid, id int64) error {
	_, err := p.client.request(ctx, http.MethodPut, issuePath(pid, id), nil, map[string]string{"state_event": "reopen"}, nil)
	return err
}

// ChildIssueReopened checks issue history against the linked MR's merge time.
func (p *Provider) ChildIssueReopened(ctx context.Context, pid, iid, mrID int64) (bool, error) {
	if err := positiveIDs(pid, iid, mrID); err != nil {
		return false, err
	}
	mr, err := p.client.MergeRequest(ctx, pid, mrID)
	if err != nil {
		return false, err
	}
	if mr.State != "merged" || mr.MergedAt == nil || mr.MergedAt.IsZero() {
		return false, fmt.Errorf("GitLab MR !%d has no confirmed merge time", mrID)
	}
	type stateEvent struct {
		State     string    `json:"state"`
		CreatedAt time.Time `json:"created_at"`
	}
	events, err := collection[stateEvent](ctx, p.client, issuePath(pid, iid)+"/resource_state_events", nil)
	if err != nil {
		return false, err
	}
	for _, event := range events {
		if (event.State == "opened" || event.State == "reopened") && !event.CreatedAt.Before(*mr.MergedAt) {
			return true, nil
		}
	}
	return false, nil
}
