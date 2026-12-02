// Package github implements Gomlin's issue provider for GitHub.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type Provider struct {
	account      config.Account
	api, graphql string
	http         *http.Client
	mu           sync.RWMutex
	repos        map[int64]repository
	user         user
}
type user struct {
	ID    int64
	Login string
}
type repository struct {
	ID                 int64
	FullName           string `json:"full_name"`
	DefaultBranch      string `json:"default_branch"`
	Description        string
	Archived, Disabled bool
	Permissions        struct{ Push bool }
}

func New(a config.Account) *Provider {
	api, graphql := a.URL+"/api/v3", a.URL+"/api/graphql"
	if strings.EqualFold(a.URL, "https://github.com") {
		api = "https://api.github.com"
		graphql = api + "/graphql"
	}
	return &Provider{account: a, api: api, graphql: graphql, http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type httpError int

func (e httpError) Error() string                { return fmt.Sprintf("GitHub API returned HTTP %d", e) }
func (e httpError) AuthenticationRequired() bool { return e == 401 }

func (e httpError) Is(err error) bool {
	return e == http.StatusNotFound && err == issues.ErrNotFound
}

func (p *Provider) request(ctx context.Context, method, path string, body, out any) (http.Header, error) {
	target := p.api + path
	if path == "graphql" {
		target = p.graphql
	}
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, &buf)
	if err != nil {
		return nil, err
	}
	token, err := config.Secret(p.account.TokenFile)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, httpError(res.StatusCode)
	}
	if out != nil {
		const limit = 8 << 20
		raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > limit {
			return nil, errors.New("GitHub response exceeds size limit")
		}
		if err = json.Unmarshal(raw, out); err != nil {
			return nil, err
		}
	}
	return res.Header, nil
}
func (p *Provider) call(ctx context.Context, method, path string, body, out any) error {
	_, err := p.request(ctx, method, path, body, out)
	return err
}
func list[T any](ctx context.Context, p *Provider, path string, q url.Values) ([]T, error) {
	if q == nil {
		q = url.Values{}
	} else {
		qCopy := url.Values{}
		for k, v := range q {
			qCopy[k] = v
		}
		q = qCopy
	}
	q.Set("per_page", "100")
	var result []T
	for page := 1; page <= 100; page++ {
		q.Set("page", strconv.Itoa(page))
		var items []T
		header, err := p.request(ctx, "GET", path+"?"+q.Encode(), nil, &items)
		if err != nil {
			return nil, err
		}
		result = append(result, items...)
		if !strings.Contains(header.Get("Link"), `rel="next"`) {
			return result, nil
		}
	}
	return nil, errors.New("GitHub pagination limit exceeded")
}
func (p *Provider) graph(ctx context.Context, query string, vars map[string]any, out any) error {
	var res struct {
		Data   json.RawMessage
		Errors []json.RawMessage
	}
	if err := p.call(ctx, "POST", "graphql", map[string]any{"query": query, "variables": vars}, &res); err != nil {
		return err
	}
	if len(res.Errors) > 0 || len(res.Data) == 0 || string(res.Data) == "null" {
		return errors.New("GitHub GraphQL operation failed")
	}
	if out != nil {
		return json.Unmarshal(res.Data, out)
	}
	return nil
}
func (p *Provider) Check(ctx context.Context) error {
	var u user
	if err := p.call(ctx, "GET", "/user", nil, &u); err != nil {
		return err
	}
	if u.ID < 1 || u.Login == "" {
		return errors.New("GitHub login returned no user")
	}
	p.mu.Lock()
	p.user = u
	p.mu.Unlock()
	return nil
}
func (p *Provider) repo(pid int64) (repository, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	r, ok := p.repos[pid]
	if !ok {
		return r, errors.New("GitHub repository is not enrolled")
	}
	return r, nil
}
func (r repository) path() string { return "/repos/" + r.FullName }

var _ issues.Provider = (*Provider)(nil)
