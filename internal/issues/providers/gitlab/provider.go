package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type Provider struct {
	client *Client
	cfg    config.Config
}

func NewProvider(c config.Config) (*Provider, error) {
	token, e := config.Secret(c.GitLab.TokenFile)
	if e != nil {
		return nil, e
	}
	api, e := New(c.GitLab.URL, token, false)
	if e != nil {
		return nil, e
	}
	api.credential = func() (string, error) { return config.Secret(c.GitLab.TokenFile) }
	api.token = ""
	return &Provider{api, c}, nil
}
func (p *Provider) Check(ctx context.Context) error {
	u, e := p.client.User(ctx)
	if e != nil {
		return e
	}
	if u.ID < 1 {
		return errors.New("GitLab login returned no user")
	}
	return nil
}
func (p *Provider) Projects(ctx context.Context, settings config.Config) ([]issues.Project, error) {
	all, e := p.client.MemberProjects(ctx)
	if e != nil {
		return nil, e
	}
	out := []issues.Project{}
	for _, r := range all {
		if r.Archived || r.DefaultBranch == "" || !strings.HasPrefix(r.PathWithNamespace, p.cfg.GitLab.Group+"/") {
			continue
		}
		f, e := p.client.RepositoryFile(ctx, r.ID, ".gomlin.json", r.DefaultBranch)
		if IsNotFound(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		policy, on, e := settings.Project(f.Content, r.DefaultBranch, issues.Ready)
		if e != nil {
			return nil, fmt.Errorf("%s enrollment: %w", r.PathWithNamespace, e)
		}
		if on {
			local, err := issues.ProjectSkills(policy, func(path string) ([]byte, error) {
				file, err := p.client.RepositoryFile(ctx, r.ID, path, f.CommitID)
				return file.Content, err
			})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.PathWithNamespace, err)
			}
			project := issues.Project{Skills: local, ID: r.ID, Name: r.PathWithNamespace, Description: r.Description, Branch: r.DefaultBranch, Clone: r.HTTPURL, Policy: policy}
			if web, err := url.Parse(r.WebURL); err == nil && web.Hostname() != "" && web.User == nil &&
				(web.Scheme == "https" || web.Scheme == "http") && web.RawQuery == "" && !web.ForceQuery && web.Fragment == "" {
				base := strings.TrimRight(web.String(), "/")
				project.IssueURLPrefix = base + "/-/issues/"
				project.MRURLPrefix = base + "/-/merge_requests/"
			}
			out = append(out, project)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func ticket(v Issue) issues.Ticket {
	return issues.Ticket{ID: v.IID, Title: v.Title, Body: v.Description, URL: v.WebURL, Labels: v.Labels, State: v.State}
}
func (p *Provider) Tickets(ctx context.Context, pid int64, label string) ([]issues.Ticket, error) {
	v, e := p.client.Issues(ctx, pid, label)
	a := []issues.Ticket{}
	for _, i := range v {
		a = append(a, ticket(i))
	}
	return a, e
}
func (p *Provider) Ticket(ctx context.Context, pid, id int64) (issues.Ticket, error) {
	v, e := p.client.Issue(ctx, pid, id)
	return ticket(v), e
}
func (p *Provider) Save(ctx context.Context, pid, id int64, title, body, label string) (issues.Ticket, error) {
	data := map[string]string{"title": title, "description": body}
	method, path := http.MethodPost, projectPath(pid)+"/issues"
	if id != 0 {
		old, e := p.client.Issue(ctx, pid, id)
		if e != nil {
			return issues.Ticket{}, e
		}
		if old.State != "opened" || !slices.Contains(old.Labels, issues.Draft) {
			return issues.Ticket{}, errors.New("issue is no longer an open draft")
		}
		method, path = http.MethodPut, issuePath(pid, id)
		if label != "" {
			data["add_labels"] = label
		}
		if label != issues.Draft {
			data["remove_labels"] = issues.Draft
		}
	} else if label != "" {
		data["labels"] = label
	}
	var out Issue
	_, e := p.client.request(ctx, method, path, nil, data, &out)
	return ticket(out), e
}
func (p *Provider) Labels(ctx context.Context, pid, id int64, add string, remove []string) error {
	all := slices.Clone(remove)
	if add != "" {
		all = append(all, add)
	}
	return p.client.SetStage(ctx, pid, id, add, all)
}
func (p *Provider) Comment(ctx context.Context, pid, id int64, text string) (int64, error) {
	return p.client.PublishNote(ctx, pid, id, text)
}
func (p *Provider) NotesFor(ctx context.Context, pid, id int64) ([]issues.Note, error) {
	v, e := p.client.Notes(ctx, pid, id)
	var a []issues.Note
	for _, n := range v {
		a = append(a, issues.Note{ID: n.ID, Body: n.Body, Author: n.Author.ID, System: n.System})
	}
	return a, e
}
func mr(x MergeRequest) issues.MR {
	return issues.MR{ID: x.IID, Draft: x.Draft, Source: x.SourceBranch, Target: x.TargetBranch, Head: x.SHA, URL: x.WebURL, State: x.State}
}
func (p *Provider) FindOpenMR(ctx context.Context, pid int64, source, target string) (issues.MR, error) {
	v, e := p.client.MergeRequests(ctx, pid, source)
	if e != nil {
		return issues.MR{}, e
	}
	var mismatch issues.MR
	for _, m := range v {
		if m.SourceProjectID != pid || m.SourceBranch != source || m.State != "opened" {
			continue
		}
		if m.TargetBranch == target {
			return mr(m), nil
		}
		if mismatch.ID == 0 {
			mismatch = mr(m)
		}
	}
	if mismatch.ID != 0 {
		return mismatch, issues.ErrMRTarget
	}
	return issues.MR{}, nil
}

func (p *Provider) EnsureMR(ctx context.Context, pid int64, source, target, title, body string) (issues.MR, error) {
	existing, err := p.FindOpenMR(ctx, pid, source, target)
	if err != nil || existing.ID != 0 {
		return existing, err
	}
	if !draftPrefix.MatchString(title) {
		title = "Draft: " + title
	}
	m, e := p.client.CreateMergeRequest(ctx, pid, source, target, title, body)
	return mr(m), e
}
func (p *Provider) GetMR(ctx context.Context, pid, id int64) (issues.MR, error) {
	m, e := p.client.MergeRequest(ctx, pid, id)
	return mr(m), e
}
func (p *Provider) SetMRDraft(ctx context.Context, pid int64, expected issues.MR, draft bool) error {
	return p.client.SetDraft(ctx, pid, expected.ID, draft, MergeRequest{
		SourceBranch: expected.Source, TargetBranch: expected.Target, SHA: expected.Head,
	})
}

func (p *Provider) PipelineState(ctx context.Context, pid, id int64, head string) (string, error) {
	v, e := p.client.MRPipelines(ctx, pid, id)
	if e != nil {
		return "", e
	}
	var last Pipeline
	for _, x := range v {
		if x.SHA == head && x.ID > last.ID {
			last = x
		}
	}
	if last.ID == 0 {
		return "pending", nil
	}
	if last.Status == "failed" {
		type job struct {
			Name, Stage string
			Reason      string `json:"failure_reason"`
			URL         string `json:"web_url"`
		}
		jobs, err := collection[job](ctx, p.client, projectPath(pid)+"/pipelines/"+strconv.FormatInt(last.ID, 10)+"/jobs", url.Values{"scope[]": {"failed"}})
		detail := fmt.Sprintf("pipeline %d failed on %s", last.ID, head)
		if err == nil {
			for _, j := range jobs[:min(8, len(jobs))] {
				detail += fmt.Sprintf("\n%s / %s: %s %s", j.Stage, j.Name, j.Reason, j.URL)
			}
		}
		return "", errors.New(detail)
	}
	return last.Status, nil
}

var _ issues.Provider = (*Provider)(nil)

func (p *Provider) FindMarker(ctx context.Context, pid int64, marker string) (issues.Ticket, bool, error) {
	a, e := p.client.User(ctx)
	if e != nil {
		return issues.Ticket{}, false, e
	}
	t, ok, e := p.client.FindPlannerIssue(ctx, pid, a.ID, marker)
	return ticket(t), ok, e
}
