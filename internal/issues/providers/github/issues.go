package github

import (
	"context"

	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/issues"
)

type label struct{ Name string }
type issue struct {
	ID, Number         int64
	Title, Body, State string
	URL                string `json:"html_url"`
	Labels             []label
	User               user
	PullRequest        *struct{} `json:"pull_request"`
}

func (i issue) ticket() issues.Ticket {
	t := issues.Ticket{ID: i.Number, Title: i.Title, Body: i.Body, State: i.State, URL: i.URL}
	if t.State == "open" {
		t.State = "opened"
	}
	for _, l := range i.Labels {
		t.Labels = append(t.Labels, l.Name)
	}
	return t
}
func (r repository) issue(id int64) string { return fmt.Sprintf("%s/issues/%d", r.path(), id) }
func (p *Provider) getIssue(ctx context.Context, r repository, id int64) (issue, error) {
	var i issue
	err := p.call(ctx, "GET", r.issue(id), nil, &i)
	if err == nil && (i.PullRequest != nil || i.Number != id || id <= 0) {
		err = errors.New("GitHub did not return the requested issue")
	}
	return i, err
}
func (p *Provider) Tickets(ctx context.Context, pid int64, filter string) ([]issues.Ticket, error) {
	r, err := p.repo(pid)
	if err != nil {
		return nil, err
	}
	items, err := list[issue](ctx, p, r.path()+"/issues", url.Values{"state": {"open"}, "labels": {filter}})
	if err != nil {
		return nil, err
	}
	var out []issues.Ticket
	for _, i := range items {
		if i.PullRequest == nil {
			out = append(out, i.ticket())
		}
	}
	return out, nil
}
func (p *Provider) Ticket(ctx context.Context, pid, id int64) (issues.Ticket, error) {
	r, err := p.repo(pid)
	if err != nil {
		return issues.Ticket{}, err
	}
	i, err := p.getIssue(ctx, r, id)
	return i.ticket(), err
}
func (p *Provider) Save(ctx context.Context, pid, id int64, title, body, stage string) (issues.Ticket, error) {
	r, err := p.repo(pid)
	if err != nil {
		return issues.Ticket{}, err
	}
	data := map[string]any{"title": title, "body": body}
	method, path := "POST", r.path()+"/issues"
	if id != 0 {
		i, err := p.getIssue(ctx, r, id)
		if err != nil {
			return issues.Ticket{}, err
		}
		if !i.ticket().IsOpenDraft() {
			return issues.Ticket{}, errors.New("issue is no longer an open draft")
		}
		method, path = "PATCH", r.issue(id)
	} else if stage != "" {
		if err = p.ensureLabel(ctx, r, stage); err != nil {
			return issues.Ticket{}, err
		}
		data["labels"] = []string{stage}
	}
	var i issue
	if err = p.call(ctx, method, path, data, &i); err != nil {
		return issues.Ticket{}, err
	}
	if id == 0 && stage != "" && !slices.Contains(i.ticket().Labels, stage) {
		return issues.Ticket{}, fmt.Errorf("GitHub created issue #%d without its workflow label", i.Number)
	}
	if id != 0 && stage != issues.Draft {
		if err = p.Labels(ctx, pid, id, stage, []string{issues.Draft}); err != nil {
			return issues.Ticket{}, err
		}
		return p.Ticket(ctx, pid, id)
	}
	return i.ticket(), nil
}

// A newly enrolled repository may not have Gomlin's workflow labels yet.
func (p *Provider) ensureLabel(ctx context.Context, r repository, name string) error {
	path := r.path() + "/labels/" + url.PathEscape(name)
	err := p.call(ctx, "GET", path, nil, nil)
	if !errors.Is(err, httpError(404)) {
		return err
	}
	err = p.call(ctx, "POST", r.path()+"/labels", map[string]string{"name": name, "color": "3572A5"}, nil)
	if errors.Is(err, httpError(422)) {
		return p.call(ctx, "GET", path, nil, nil)
	}
	return err
}

func (p *Provider) Labels(ctx context.Context, pid, id int64, add string, remove []string) error {
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	path := r.issue(id) + "/labels"
	if add != "" {
		if err = p.ensureLabel(ctx, r, add); err != nil {
			return err
		}
		var labels []label
		if err = p.call(ctx, "POST", path, map[string]any{"labels": []string{add}}, &labels); err != nil {
			return err
		}
		if !slices.ContainsFunc(labels, func(l label) bool { return l.Name == add }) {
			return errors.New("GitHub did not confirm the workflow label")
		}
	}
	for _, name := range remove {
		if name == add || name == "" {
			continue
		}
		err = p.call(ctx, "DELETE", path+"/"+url.PathEscape(name), nil, nil)
		if err != nil && !errors.Is(err, httpError(404)) {
			return err
		}
	}
	return nil
}
func (p *Provider) Comment(ctx context.Context, pid, id int64, body string) (int64, error) {
	r, err := p.repo(pid)
	if err != nil {
		return 0, err
	}
	var comment struct{ ID int64 }
	err = p.call(ctx, "POST", r.issue(id)+"/comments", map[string]string{"body": body}, &comment)
	return comment.ID, err
}
func (p *Provider) NotesFor(ctx context.Context, pid, id int64) ([]issues.Note, error) {
	r, err := p.repo(pid)
	if err != nil {
		return nil, err
	}
	rows, err := list[struct {
		ID   int64
		Body string
		User user
	}](ctx, p, r.issue(id)+"/comments", nil)
	if err != nil {
		return nil, err
	}
	var out []issues.Note
	for _, i := range rows {
		out = append(out, issues.Note{ID: i.ID, Body: i.Body, Author: i.User.ID})
	}
	return out, nil
}
func (p *Provider) FindMarker(ctx context.Context, pid int64, marker string) (issues.Ticket, bool, error) {
	r, err := p.repo(pid)
	if err != nil {
		return issues.Ticket{}, false, err
	}
	p.mu.RLock()
	bot := p.user
	p.mu.RUnlock()
	if bot.ID < 1 || marker == "" {
		return issues.Ticket{}, false, errors.New("missing GitHub publication identity")
	}
	items, err := list[issue](ctx, p, r.path()+"/issues", url.Values{"state": {"all"}, "creator": {bot.Login}})
	if err != nil {
		return issues.Ticket{}, false, err
	}
	var found issues.Ticket
	for _, i := range items {
		if i.PullRequest == nil && i.User.ID == bot.ID && strings.Contains(i.Body, marker) {
			if found.ID != 0 {
				return issues.Ticket{}, false, errors.New("multiple GitHub issues have the same publication marker")
			}
			found = i.ticket()
		}
	}
	return found, found.ID != 0, nil
}
func (p *Provider) setIssueState(ctx context.Context, pid, id int64, state string) error {
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	return p.call(ctx, "PATCH", r.issue(id), map[string]string{"state": state}, nil)
}
func (p *Provider) CloseTicket(ctx context.Context, pid, id int64) error {
	return p.setIssueState(ctx, pid, id, "closed")
}
func (p *Provider) ReopenTicket(ctx context.Context, pid, id int64) error {
	return p.setIssueState(ctx, pid, id, "open")
}
func (p *Provider) Link(ctx context.Context, pid, parent int64, children []int64) error {
	r, err := p.repo(pid)
	if err != nil {
		return err
	}
	path := r.issue(parent) + "/sub_issues"
	existing, err := list[issue](ctx, p, path, nil)
	if err != nil {
		return err
	}
	for _, child := range children {
		i, err := p.getIssue(ctx, r, child)
		if err != nil {
			return err
		}
		if i.ID <= 0 {
			return errors.New("GitHub returned an invalid sub-issue ID")
		}
		if slices.ContainsFunc(existing, func(link issue) bool { return link.ID == i.ID }) {
			continue
		}
		if err = p.call(ctx, "POST", path, map[string]int64{"sub_issue_id": i.ID}, nil); err != nil {
			return err
		}
	}
	return nil
}
func (p *Provider) ChildIssueReopened(ctx context.Context, pid, id, mrID int64) (bool, error) {
	r, err := p.repo(pid)
	if err != nil {
		return false, err
	}
	pr, err := p.pull(ctx, r, mrID)
	if err != nil {
		return false, err
	}
	if pr.MergedAt == nil {
		return false, errors.New("GitHub pull request has no confirmed merge time")
	}
	type stateEvent struct {
		Event   string
		Created time.Time `json:"created_at"`
	}
	events, err := list[stateEvent](ctx, p, r.issue(id)+"/events", nil)
	if err != nil {
		return false, err
	}
	for _, event := range events {
		if event.Event == "reopened" && !event.Created.Before(*pr.MergedAt) {
			return true, nil
		}
	}
	return false, nil
}
