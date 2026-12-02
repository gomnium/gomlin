package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func positiveIDs(ids ...int64) error {
	for _, id := range ids {
		if id <= 0 {
			return errors.New("GitLab identifiers must be positive")
		}
	}
	return nil
}

func projectPath(id int64) string { return "/projects/" + strconv.FormatInt(id, 10) }
func issuePath(pid, iid int64) string {
	return projectPath(pid) + "/issues/" + strconv.FormatInt(iid, 10)
}
func mrPath(pid, iid int64) string {
	return projectPath(pid) + "/merge_requests/" + strconv.FormatInt(iid, 10)
}

func (c *Client) User(ctx context.Context) (User, error) {
	var result User
	_, err := c.request(ctx, http.MethodGet, "/user", nil, nil, &result)
	return result, err
}

func (c *Client) Project(ctx context.Context, id int64) (Project, error) {
	var result Project
	if err := positiveIDs(id); err != nil {
		return result, err
	}
	_, err := c.request(ctx, http.MethodGet, projectPath(id), nil, nil, &result)
	return result, err
}

func (c *Client) Issues(ctx context.Context, pid int64, label string) ([]Issue, error) {
	if err := positiveIDs(pid); err != nil {
		return nil, err
	}
	q := url.Values{"state": {"opened"}, "scope": {"all"}, "order_by": {"created_at"}, "sort": {"asc"}}
	if label != "" {
		q.Set("labels", label)
	}
	return collection[Issue](ctx, c, projectPath(pid)+"/issues", q)
}

func (c *Client) Issue(ctx context.Context, pid, iid int64) (Issue, error) {
	var result Issue
	if err := positiveIDs(pid, iid); err != nil {
		return result, err
	}
	_, err := c.request(ctx, http.MethodGet, issuePath(pid, iid), nil, nil, &result)
	return result, err
}

func (c *Client) Notes(ctx context.Context, pid, iid int64) ([]Note, error) {
	if err := positiveIDs(pid, iid); err != nil {
		return nil, err
	}
	return collection[Note](ctx, c, issuePath(pid, iid)+"/notes", url.Values{"sort": {"asc"}, "order_by": {"created_at"}})
}

// SetStage preserves unrelated labels through GitLab's additive/removal fields.
// An empty stage clears the listed workflow stages without adding a new one.
func (c *Client) SetStage(ctx context.Context, pid, iid int64, stage string, allStages []string) error {
	if err := positiveIDs(pid, iid); err != nil {
		return err
	}
	found := stage == ""
	seen := make(map[string]bool)
	var remove []string
	for _, label := range allStages {
		if label == "" || strings.ContainsAny(label, ",\r\n") {
			return errors.New("workflow stages must be nonempty single labels")
		}
		if label == stage {
			found = true
		} else if !seen[label] {
			remove = append(remove, label)
		}
		seen[label] = true
	}
	if !found || len(allStages) == 0 {
		return errors.New("workflow stage is not in the configured stage list")
	}
	_, err := c.request(ctx, http.MethodPut, issuePath(pid, iid), nil, map[string]string{
		"add_labels": stage, "remove_labels": strings.Join(remove, ","),
	}, nil)
	return err
}

func (c *Client) AddNote(ctx context.Context, pid, iid int64, body string) error {
	if err := positiveIDs(pid, iid); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("GitLab note must not be empty")
	}
	_, err := c.request(ctx, http.MethodPost, issuePath(pid, iid)+"/notes", nil, map[string]string{"body": body}, nil)
	return err
}

// PublishNote returns the forge sequence number for decisions that must follow publication.
func (c *Client) PublishNote(ctx context.Context, pid, iid int64, body string) (int64, error) {
	var note Note
	if err := positiveIDs(pid, iid); err != nil {
		return 0, err
	}
	_, err := c.request(ctx, http.MethodPost, issuePath(pid, iid)+"/notes", nil, map[string]string{"body": body}, &note)
	if err == nil && note.ID <= 0 {
		return 0, errors.New("GitLab omitted the published note ID")
	}
	return note.ID, err
}

func (c *Client) Branch(ctx context.Context, pid int64, name string) (Branch, error) {
	var result Branch
	if err := positiveIDs(pid); err != nil {
		return result, err
	}
	if name == "" {
		return result, errors.New("branch name must not be empty")
	}
	_, err := c.request(ctx, http.MethodGet, projectPath(pid)+"/repository/branches/"+url.PathEscape(name), nil, nil, &result)
	return result, err
}

// MergeRequests returns open MRs for the exact source branch. The caller must
// additionally check target_branch before adopting an existing MR.
func (c *Client) MergeRequests(ctx context.Context, pid int64, source string) ([]MergeRequest, error) {
	if err := positiveIDs(pid); err != nil {
		return nil, err
	}
	if source == "" {
		return nil, errors.New("source branch must not be empty")
	}
	return collection[MergeRequest](ctx, c, projectPath(pid)+"/merge_requests", url.Values{"state": {"opened"}, "source_branch": {source}})
}

func (c *Client) MergeRequest(ctx context.Context, pid, iid int64) (MergeRequest, error) {
	var result MergeRequest
	if err := positiveIDs(pid, iid); err != nil {
		return result, err
	}
	_, err := c.request(ctx, http.MethodGet, mrPath(pid, iid), nil, nil, &result)
	return result, err
}

func (c *Client) CreateMergeRequest(ctx context.Context, pid int64, source, target, title, description string) (MergeRequest, error) {
	var result MergeRequest
	if err := positiveIDs(pid); err != nil {
		return result, err
	}
	if source == "" || target == "" || source == target || strings.TrimSpace(title) == "" {
		return result, errors.New("MR requires distinct source and target branches and a title")
	}
	_, err := c.request(ctx, http.MethodPost, projectPath(pid)+"/merge_requests", nil, map[string]any{
		"source_branch": source, "target_branch": target, "title": title,
		"description": description, "remove_source_branch": true,
	}, &result)
	return result, err
}

var draftPrefix = regexp.MustCompile(`(?i)^(?:draft:|wip:|\[draft\]|\[wip\]|\(draft\)|\(wip\))\s*`)

func (c *Client) SetDraft(ctx context.Context, pid, iid int64, draft bool, expected ...MergeRequest) error {
	mr, err := c.MergeRequest(ctx, pid, iid)
	if err != nil {
		return err
	}
	checkCandidate := func(m MergeRequest) error {
		if len(expected) == 0 {
			return nil
		}
		want := expected[0]
		if m.State != "opened" {
			return errors.New("MR is no longer open")
		}
		if !draft && (m.SHA != want.SHA || m.SourceBranch != want.SourceBranch || m.TargetBranch != want.TargetBranch) {
			return errors.New("MR changed before its Draft state could be confirmed")
		}
		return nil
	}
	if err := checkCandidate(mr); err != nil {
		return err
	}
	title := mr.Title
	if draft {
		if mr.Draft {
			return nil
		}
		if !draftPrefix.MatchString(title) {
			title = "Draft: " + title
		}
	} else {
		for draftPrefix.MatchString(title) {
			title = draftPrefix.ReplaceAllString(title, "")
		}
	}
	if !draft && title == mr.Title {
		if mr.Draft != draft {
			return errors.New("MR Draft state does not match its title")
		}
		return nil
	}
	if strings.TrimSpace(title) == "" {
		return errors.New("cannot remove draft marker from an empty MR title")
	}
	var updated MergeRequest
	if _, err = c.request(ctx, http.MethodPut, mrPath(pid, iid), nil, map[string]string{"title": title}, &updated); err != nil {
		return err
	}
	if err = checkCandidate(updated); err != nil {
		// The candidate can move between GitLab's GET and title update.
		// Restore Draft immediately if the changed MR is still open.
		if updated.State == "opened" && !draft {
			err = errors.Join(err, c.SetDraft(ctx, pid, iid, true, updated))
		}
		return err
	}
	if updated.Draft != draft {
		return errors.New("GitLab did not confirm the requested MR Draft state")
	}
	return nil
}

func (c *Client) MRPipelines(ctx context.Context, pid, mriid int64) ([]Pipeline, error) {
	if err := positiveIDs(pid, mriid); err != nil {
		return nil, err
	}
	return collection[Pipeline](ctx, c, mrPath(pid, mriid)+"/pipelines", nil)
}

func (c *Client) Pipeline(ctx context.Context, pid, id int64) (Pipeline, error) {
	var result Pipeline
	if err := positiveIDs(pid, id); err != nil {
		return result, err
	}
	_, err := c.request(ctx, http.MethodGet, projectPath(pid)+"/pipelines/"+strconv.FormatInt(id, 10), nil, nil, &result)
	return result, err
}

func (c *Client) CreateMRPipeline(ctx context.Context, pid, iid int64) (Pipeline, error) {
	var result Pipeline
	if err := positiveIDs(pid, iid); err != nil {
		return result, err
	}
	_, err := c.request(ctx, http.MethodPost, mrPath(pid, iid)+"/pipelines", nil, nil, &result)
	return result, err
}

func (c *Client) LabelEvents(ctx context.Context, pid, iid int64) ([]LabelEvent, error) {
	if err := positiveIDs(pid, iid); err != nil {
		return nil, err
	}
	return collection[LabelEvent](ctx, c, issuePath(pid, iid)+"/resource_label_events", nil)
}

// ConfirmMissingIssue requires authenticated project and issue collection access.
// Developer access is deliberately conservative: weaker/unknown permissions may
// hide confidential issues, so a 404 cannot safely establish permanent absence.
func (c *Client) ConfirmMissingIssue(ctx context.Context, pid, iid int64) error {
	user, err := c.User(ctx)
	if err != nil {
		return fmt.Errorf("verify authenticated identity: %w", err)
	}
	if user.ID <= 0 {
		return errors.New("cannot establish authenticated GitLab identity")
	}
	project, err := c.Project(ctx, pid)
	if err != nil {
		return fmt.Errorf("verify project access: %w", err)
	}
	if project.ID != pid || (project.Permissions.ProjectAccess.AccessLevel < 30 && project.Permissions.GroupAccess.AccessLevel < 30) {
		return errors.New("cannot establish Developer access to project issues; check bot membership and confidential issue permissions")
	}
	issues, err := collection[Issue](ctx, c, projectPath(pid)+"/issues", url.Values{"state": {"all"}, "scope": {"all"}, "iids[]": {strconv.FormatInt(iid, 10)}})
	if err != nil {
		return fmt.Errorf("verify project issue access: %w", err)
	}
	for _, issue := range issues {
		if issue.IID == iid {
			return errors.New("issue collection still contains the issue; check issue access")
		}
	}
	return nil
}

// DependencySatisfied reads the referenced issue on this GitLab instance.
// closed_by lists merge requests whose merge closes the issue.
func (c *Client) DependencySatisfied(ctx context.Context, pid int64, project string, iid int64, required string) (bool, error) {
	path := projectPath(pid)
	if project != "" {
		path = "/projects/" + url.PathEscape(project)
	}
	path += "/issues/" + strconv.FormatInt(iid, 10)
	var issue Issue
	if _, err := c.request(ctx, http.MethodGet, path, nil, nil, &issue); err != nil {
		return false, err
	}
	if issue.IID != iid {
		return false, errors.New("dependency response has an unexpected issue identity")
	}
	if issue.State != "closed" {
		return false, nil
	}
	if required == "closed" {
		return true, nil
	}
	mrs, err := collection[MergeRequest](ctx, c, path+"/closed_by", nil)
	if err != nil {
		return false, err
	}
	for _, mr := range mrs {
		if mr.State == "merged" {
			return true, nil
		}
	}
	return false, nil
}

// CreateIssue deliberately leaves workflow labels unset until the whole approved
// publication exists.
func (c *Client) CreateIssue(ctx context.Context, pid int64, title, description string) (Issue, error) {
	var issue Issue
	_, err := c.request(ctx, http.MethodPost, projectPath(pid)+"/issues", nil, map[string]string{"title": title, "description": description}, &issue)
	return issue, err
}
func (c *Client) FindPlannerIssue(ctx context.Context, pid, author int64, marker string) (Issue, bool, error) {
	term := strings.TrimSuffix(strings.TrimPrefix(marker, "<!-- gomlin-plan:"), " -->")
	items, err := collection[Issue](ctx, c, projectPath(pid)+"/issues", url.Values{"scope": {"all"}, "state": {"all"}, "in": {"description"}, "search": {strings.SplitN(term, ":", 2)[0]}, "author_id": {strconv.FormatInt(author, 10)}})
	if err != nil {
		return Issue{}, false, err
	}
	var found Issue
	for _, item := range items {
		if item.Author.ID == author && strings.Contains(item.Description, marker) {
			if found.IID != 0 {
				return Issue{}, false, errors.New("multiple issues have the same publication marker")
			}
			found = item
		}
	}
	return found, found.IID > 0, nil
}

// LinkIssues adds missing same-project relationships. Read-back makes a retry
// safe after GitLab accepted a link but its response was lost.
func (c *Client) LinkIssues(ctx context.Context, project, parent int64, children []int64) error {
	if err := positiveIDs(project, parent); err != nil {
		return err
	}
	path := issuePath(project, parent) + "/links"
	links, err := collection[struct {
		Project int64 `json:"project_id"`
		IID     int64 `json:"iid"`
	}](ctx, c, path, nil)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, link := range links {
		if link.Project == project {
			seen[link.IID] = true
		}
	}
	for _, child := range children {
		if seen[child] {
			continue
		}
		if err := positiveIDs(child); err != nil {
			return err
		}
		_, err = c.request(ctx, http.MethodPost, path, nil, map[string]any{"target_project_id": project, "target_issue_iid": child, "link_type": "relates_to"}, nil)
		if err != nil {
			return err
		}
		seen[child] = true
	}
	return nil
}
