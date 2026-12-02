package github

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/issues"
)

type pullRef struct {
	Ref, SHA string
	Repo     struct{ ID int64 }
}
type pullRequest struct {
	Number     int64
	Node       string `json:"node_id"`
	URL        string `json:"html_url"`
	Draft      bool
	State      string
	MergedAt   *time.Time `json:"merged_at"`
	Head, Base pullRef
}

func (pr pullRequest) mr() issues.MR {
	state := pr.State
	if pr.MergedAt != nil {
		state = "merged"
	} else if state == "open" {
		state = "opened"
	}
	return issues.MR{ID: pr.Number, Head: pr.Head.SHA, Source: pr.Head.Ref, Target: pr.Base.Ref, Draft: pr.Draft, State: state, URL: pr.URL}
}
func (p *Provider) pull(ctx context.Context, r repository, id int64) (pullRequest, error) {
	var pr pullRequest
	err := p.call(ctx, "GET", fmt.Sprintf("%s/pulls/%d", r.path(), id), nil, &pr)
	if err == nil && (pr.Number != id || pr.Head.Repo.ID != r.ID || pr.Base.Repo.ID != r.ID) {
		err = errors.New("GitHub pull request does not belong to this repository")
	}
	return pr, err
}
func (p *Provider) GetMR(ctx context.Context, pid, id int64) (issues.MR, error) {
	r, err := p.repo(pid)
	if err != nil {
		return issues.MR{}, err
	}
	pr, err := p.pull(ctx, r, id)
	return pr.mr(), err
}
func (p *Provider) FindOpenMR(ctx context.Context, pid int64, source, target string) (issues.MR, error) {
	r, err := p.repo(pid)
	if err != nil {
		return issues.MR{}, err
	}
	owner, _, _ := strings.Cut(r.FullName, "/")
	pulls, err := list[pullRequest](ctx, p, r.path()+"/pulls", url.Values{"head": {owner + ":" + source}, "state": {"open"}})
	if err != nil {
		return issues.MR{}, err
	}
	var other issues.MR
	for _, pr := range pulls {
		if pr.State != "open" || pr.Head.Repo.ID != pid || pr.Base.Repo.ID != pid || pr.Head.Ref != source {
			continue
		}
		if pr.Base.Ref == target {
			return pr.mr(), nil
		}
		other = pr.mr()
	}
	if other.ID != 0 {
		return other, issues.ErrMRTarget
	}
	return issues.MR{}, nil
}
func (p *Provider) EnsureMR(ctx context.Context, pid int64, source, target, title, body string) (issues.MR, error) {
	mr, err := p.FindOpenMR(ctx, pid, source, target)
	if err != nil || mr.ID != 0 {
		return mr, err
	}
	r, err := p.repo(pid)
	if err != nil {
		return issues.MR{}, err
	}
	var pr pullRequest
	err = p.call(ctx, "POST", r.path()+"/pulls", map[string]any{"head": source, "base": target, "title": title, "body": body, "draft": true}, &pr)
	return pr.mr(), err
}
func sameCandidate(a, b issues.MR) bool {
	return a.Head != "" && a.Head == b.Head && a.Source == b.Source && a.Target == b.Target
}
func (p *Provider) SetMRDraft(ctx context.Context, pid int64, want issues.MR, draft bool) error {
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	pr, err := p.pull(ctx, r, want.ID)
	if err != nil {
		return err
	}
	if pr.State != "open" || (!draft && !sameCandidate(pr.mr(), want)) {
		return errors.New("GitHub pull request candidate or target changed")
	}
	if pr.Draft == draft {
		return nil
	}
	mutation := `mutation($id:ID!){convertPullRequestToDraft(input:{pullRequestId:$id}){pullRequest{id}}}`
	if !draft {
		mutation = `mutation($id:ID!){markPullRequestReadyForReview(input:{pullRequestId:$id}){pullRequest{id}}}`
	}
	if err = p.graph(ctx, mutation, map[string]any{"id": pr.Node}, nil); err != nil {
		return err
	}
	pr, err = p.pull(ctx, r, want.ID)
	if err != nil {
		return err
	}
	if pr.State != "open" || pr.Draft != draft {
		return errors.New("GitHub did not confirm the requested draft state")
	}
	if !draft && !sameCandidate(pr.mr(), want) {
		return errors.Join(errors.New("GitHub candidate changed during promotion"), p.SetMRDraft(ctx, pid, pr.mr(), true))
	}
	return nil
}
func (p *Provider) EnsureBranch(ctx context.Context, pid int64, name, base string) error {
	if !strings.HasPrefix(name, "gomlin/plan-") || name == base {
		return errors.New("invalid integration branch")
	}
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	get := func(branch string) (string, error) {
		var ref struct{ Object struct{ SHA string } }
		err := p.call(ctx, "GET", r.path()+"/git/ref/heads/"+url.PathEscape(branch), nil, &ref)
		if err == nil && !fullSHA(ref.Object.SHA) {
			err = errors.New("missing GitHub branch SHA")
		}
		return ref.Object.SHA, err
	}
	if _, err = get(name); !errors.Is(err, httpError(404)) {
		return err
	}
	sha, err := get(base)
	if err != nil {
		return err
	}
	err = p.call(ctx, "POST", r.path()+"/git/refs", map[string]string{"ref": "refs/heads/" + name, "sha": sha}, nil)
	if err != nil {
		if _, check := get(name); check == nil {
			return nil
		}
	}
	return err
}
func (p *Provider) MergeChild(ctx context.Context, pid, id, parent int64, head, final string) (err error) {
	defer func() {
		var response httpError
		var network net.Error
		if errors.As(err, &network) || errors.As(err, &response) && (response == 408 || response == 429 || response >= 500) {
			err = fmt.Errorf("%w: %w", issues.ErrChildMergeRetry, err)
		}
	}()
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	target := fmt.Sprintf("gomlin/plan-%d", parent)
	if parent < 1 || !fullSHA(head) || target == final {
		return errors.New("invalid child merge target or commit")
	}
	// Fetch the current default branch before every automatic merge.
	var current repository
	if err = p.call(ctx, "GET", r.path(), nil, &current); err != nil {
		return err
	}
	if current.ID != pid || current.DefaultBranch == "" || current.DefaultBranch == target {
		return errors.New("unsafe child merge destination")
	}
	pr, err := p.pull(ctx, r, id)
	if err != nil {
		return err
	}
	if pr.Base.Ref != target || pr.Head.SHA != head {
		return errors.New("GitHub child target or verified candidate changed")
	}
	if pr.MergedAt != nil {
		return nil
	}
	if pr.State != "open" || pr.Draft {
		return errors.New("GitHub child pull request is not ready")
	}
	var res struct{ Merged bool }
	if err = p.call(ctx, "PUT", fmt.Sprintf("%s/pulls/%d/merge", r.path(), id), map[string]string{"sha": head}, &res); err != nil {
		return err
	}
	if !res.Merged {
		return errors.New("GitHub did not confirm child merge")
	}
	return nil
}
func (p *Provider) PipelineState(ctx context.Context, pid, id int64, head string) (string, error) {
	r, err := p.repo(pid)
	if err != nil {
		return "", err
	}
	if !fullSHA(head) {
		return "", errors.New("invalid GitHub CI candidate SHA")
	}
	owner, name, _ := strings.Cut(r.FullName, "/")
	var res struct {
		Repository struct {
			Object *struct {
				OID               string
				StatusCheckRollup *struct{ State string }
			}
		}
	}
	const query = `query($owner:String!,$name:String!,$head:GitObjectID!){repository(owner:$owner,name:$name){object(oid:$head){... on Commit{oid statusCheckRollup{state}}}}}`
	if err = p.graph(ctx, query, map[string]any{"owner": owner, "name": name, "head": head}, &res); err != nil {
		return "", err
	}
	commit := res.Repository.Object
	if commit == nil || commit.OID != head {
		return "", errors.New("GitHub did not return the requested CI candidate")
	}
	if commit.StatusCheckRollup != nil {
		switch commit.StatusCheckRollup.State {
		case "SUCCESS":
			return "success", nil
		case "ERROR", "FAILURE":
			return "failed", nil
		}
	}
	return "pending", nil
}
