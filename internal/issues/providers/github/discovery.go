package github

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

var repoName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func fullSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func (p *Provider) file(ctx context.Context, r repository, path, sha string) ([]byte, error) {
	var file struct {
		Type, Path, Encoding, Content string
		Size                          int
	}
	parts := strings.Split(path, "/")
	for i, v := range parts {
		if v == "" || v == "." || v == ".." {
			return nil, errors.New("invalid GitHub file path")
		}
		parts[i] = url.PathEscape(v)
	}
	err := p.call(ctx, "GET", r.path()+"/contents/"+strings.Join(parts, "/")+"?ref="+url.QueryEscape(sha), nil, &file)
	if err != nil {
		return nil, err
	}
	if file.Type != "file" || file.Path != path || file.Encoding != "base64" || file.Size > 64<<10 || len(file.Content) > 128<<10 {
		return nil, errors.New("invalid or oversized GitHub repository file")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(file.Content)
	if err != nil || len(raw) != file.Size {
		return nil, errors.New("invalid GitHub repository file content")
	}
	return raw, nil
}
func (p *Provider) Projects(ctx context.Context, c config.Config) ([]issues.Project, error) {
	all, err := list[repository](ctx, p, "/orgs/"+url.PathEscape(p.account.Group)+"/repos", nil)
	if err != nil {
		return nil, err
	}
	enrolled := map[int64]repository{}
	var out []issues.Project
	for _, r := range all {
		owner, name, ok := strings.Cut(r.FullName, "/")
		if !ok || !strings.EqualFold(owner, p.account.Group) || !repoName.MatchString(name) || name == "." || name == ".." || r.ID < 1 || r.Archived || r.Disabled || !r.Permissions.Push || r.DefaultBranch == "" {
			continue
		}
		var ref struct{ Object struct{ SHA string } }
		err = p.call(ctx, "GET", r.path()+"/git/ref/heads/"+url.PathEscape(r.DefaultBranch), nil, &ref)
		if errors.Is(err, httpError(409)) || errors.Is(err, httpError(404)) {
			continue
		} // empty repository
		if err != nil {
			return nil, err
		}
		if !fullSHA(ref.Object.SHA) {
			return nil, errors.New("GitHub returned an invalid default branch head")
		}
		raw, err := p.file(ctx, r, ".gomlin.json", ref.Object.SHA)
		if errors.Is(err, httpError(404)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		policy, on, err := c.Project(raw, r.DefaultBranch, issues.Ready)
		if err != nil {
			return nil, fmt.Errorf("%s enrollment: %w", r.FullName, err)
		}
		if !on {
			continue
		}
		skills, err := issues.ProjectSkills(policy, func(path string) ([]byte, error) { return p.file(ctx, r, path, ref.Object.SHA) })
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.FullName, err)
		}
		web := p.account.URL + "/" + r.FullName
		out = append(out, issues.Project{ID: r.ID, Name: r.FullName, Description: r.Description, Branch: r.DefaultBranch, Clone: web + ".git", Policy: policy, Skills: skills, IssueURLPrefix: web + "/issues/", MRURLPrefix: web + "/pull/"})
		enrolled[r.ID] = r
	}
	p.mu.Lock()
	p.repos = enrolled
	p.mu.Unlock()
	return out, nil
}
