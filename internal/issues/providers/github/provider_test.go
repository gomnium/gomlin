package github

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type step struct {
	method, path string
	status       int
	reply        any
	check        func(*testing.T, url.Values, map[string]any)
	more         bool
}

const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fixture(t *testing.T, steps ...step) *Provider {
	t.Helper()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("fixture-token"), 0600); err != nil {
		t.Fatal(err)
	}
	p := New(config.Account{Provider: "github", URL: "https://github.com", Group: "org", TokenFile: token})
	p.repos = map[int64]repository{17: {ID: 17, FullName: "org/repo", DefaultBranch: "main"}}
	p.user = user{ID: 99, Login: "bot"}
	i := 0
	p.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if i >= len(steps) {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		want := steps[i]
		i++
		if r.Method != want.method || r.URL.Path != want.path || r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Fatalf("request %d: %s %s", i, r.Method, r.URL)
		}
		var body map[string]any
		if r.Body != nil && r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
		}
		if want.check != nil {
			want.check(t, r.URL.Query(), body)
		}
		raw, err := json.Marshal(want.reply)
		if err != nil {
			t.Fatal(err)
		}
		header := http.Header{}
		if want.more {
			header.Set("Link", `<https://irrelevant.example/next>; rel="next"`)
		}
		return &http.Response{StatusCode: want.status, Header: header, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	t.Cleanup(func() {
		if i != len(steps) {
			t.Errorf("used %d of %d requests", i, len(steps))
		}
	})
	return p
}
func get(path string, reply any) step {
	return step{method: "GET", path: path, status: 200, reply: reply}
}
func TestDiscoveryUsesAccountAndImmutableEnrollment(t *testing.T) {
	c, err := config.Load("../../../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"enabled":true,"verify_command":"make verify"}`
	repo := map[string]any{"id": 17, "full_name": "org/repo", "default_branch": "main", "permissions": map[string]bool{"push": true}}
	first := get("/orgs/org/repos", []any{map[string]any{"id": 98, "full_name": "org/archived", "archived": true}, map[string]any{"id": 99, "full_name": "foreign/private", "permissions": map[string]bool{"push": true}, "default_branch": "main"}})
	first.more = true
	second := get("/orgs/org/repos", []any{repo})
	second.check = func(t *testing.T, q url.Values, _ map[string]any) {
		if q.Get("page") != "2" {
			t.Fatal(q)
		}
	}
	file := get("/repos/org/repo/contents/.gomlin.json", map[string]any{"type": "file", "path": ".gomlin.json", "size": len(raw), "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(raw))})
	file.check = func(t *testing.T, q url.Values, _ map[string]any) {
		if q.Get("ref") != sha {
			t.Fatal(q)
		}
	}
	p := fixture(t, get("/user", user{ID: 99, Login: "bot"}), first, second, get("/repos/org/repo/git/ref/heads/main", map[string]any{"object": map[string]string{"sha": sha}}), file)
	if err = p.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	pp, err := p.Projects(t.Context(), c)
	if err != nil || len(pp) != 1 || pp[0].ID != 17 || pp[0].Clone != "https://github.com/org/repo.git" || pp[0].MRURLPrefix != "https://github.com/org/repo/pull/" || pp[0].Policy.Verify != "make verify" {
		t.Fatal(pp, err)
	}
}
func TestIssueDiscoveryAndPublicationRecovery(t *testing.T) {
	const path = "/repos/org/repo/issues"
	rows := []any{map[string]any{"number": 1, "pull_request": map[string]string{}, "body": "<!-- marker -->", "user": user{ID: 99}}, map[string]any{"number": 7, "state": "open", "body": "<!-- marker -->", "labels": []label{{Name: issues.Ready}}, "user": user{ID: 99}}, map[string]any{"number": 8, "user": user{ID: 2}, "body": "<!-- marker -->"}}
	tickets := get(path, rows)
	tickets.check = func(t *testing.T, q url.Values, _ map[string]any) {
		if q.Get("labels") != issues.Ready || q.Get("state") != "open" {
			t.Fatal(q)
		}
	}
	markers := get(path, rows)
	markers.check = func(t *testing.T, q url.Values, _ map[string]any) {
		if q.Get("creator") != "bot" || q.Get("state") != "all" {
			t.Fatal(q)
		}
	}
	dup := get(path, append(rows, rows[1]))
	p := fixture(t, tickets, markers, dup)
	list, err := p.Tickets(t.Context(), 17, issues.Ready)
	if err != nil || len(list) != 2 || list[0].State != "opened" {
		t.Fatal(list, err)
	}
	i, ok, err := p.FindMarker(t.Context(), 17, "<!-- marker -->")
	if err != nil || !ok || i.ID != 7 {
		t.Fatal(i, ok, err)
	}
	if _, _, err = p.FindMarker(t.Context(), 17, "<!-- marker -->"); err == nil {
		t.Fatal("duplicate accepted")
	}
}
func pr(head, target string, draft bool) pullRequest {
	v := pullRequest{Number: 9, Node: "node", State: "open", Draft: draft, Head: pullRef{Ref: "gomlin/issue-7", SHA: head}, Base: pullRef{Ref: target}}
	v.Head.Repo.ID = 17
	v.Base.Repo.ID = 17
	return v
}
func graph(field string) step {
	return step{method: "POST", path: "/graphql", status: 200, reply: map[string]any{"data": map[string]any{field: map[string]any{"pullRequest": map[string]string{"id": "node"}}}}, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if !strings.Contains(fmt.Sprint(b["query"]), field) || b["variables"].(map[string]any)["id"] != "node" {
			t.Fatal(b)
		}
	}}
}
func TestPromotionRestoresDraftIfCandidateMoves(t *testing.T) {
	const path = "/repos/org/repo/pulls/9"
	old := pr(sha, "main", true)
	moved := pr(strings.Repeat("b", 40), "main", false)
	restored := moved
	restored.Draft = true
	p := fixture(t, get(path, old), graph("markPullRequestReadyForReview"), get(path, moved), get(path, moved), graph("convertPullRequestToDraft"), get(path, restored))
	if err := p.SetMRDraft(t.Context(), 17, old.mr(), false); err == nil {
		t.Fatal("promoted moving candidate")
	}
}
func TestPRTargetMismatchAndVerifiedChildMerge(t *testing.T) {
	source := "gomlin/issue-7"
	wrong := pr(sha, "wrong", true)
	fork := pr(sha, "main", true)
	fork.Head.Repo.ID = 88
	child := pr(sha, "gomlin/plan-5", false)
	merge := step{method: "PUT", path: "/repos/org/repo/pulls/9/merge", status: 200, reply: map[string]bool{"merged": true}, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if b["sha"] != sha {
			t.Fatal(b)
		}
	}}
	p := fixture(t, get("/repos/org/repo/pulls", []pullRequest{fork, wrong}), get("/repos/org/repo", map[string]any{"id": 17, "default_branch": "main"}), get("/repos/org/repo/pulls/9", child), merge)
	m, err := p.EnsureMR(t.Context(), 17, source, "main", "title", "body")
	if !errors.Is(err, issues.ErrMRTarget) || m.Target != "wrong" {
		t.Fatal(m, err)
	}
	if err = p.MergeChild(t.Context(), 17, 9, 5, sha, "main"); err != nil {
		t.Fatal(err)
	}
}
func TestCIRollupBelongsToExactCandidate(t *testing.T) {
	for _, tc := range []struct {
		oid, state, want string
		bad              bool
	}{{sha, "SUCCESS", "success", false}, {sha, "FAILURE", "failed", false}, {sha, "", "pending", false}, {strings.Repeat("b", 40), "SUCCESS", "", true}} {
		t.Run(tc.state+tc.oid[:1], func(t *testing.T) {
			commit := map[string]any{"oid": tc.oid}
			if tc.state != "" {
				commit["statusCheckRollup"] = map[string]string{"state": tc.state}
			}
			p := fixture(t, step{method: "POST", path: "/graphql", status: 200, reply: map[string]any{"data": map[string]any{"repository": map[string]any{"object": commit}}}, check: func(t *testing.T, _ url.Values, b map[string]any) {
				if b["variables"].(map[string]any)["head"] != sha {
					t.Fatal(b)
				}
			}})
			got, err := p.PipelineState(t.Context(), 17, 9, sha)
			if (err != nil) != tc.bad || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestDraftAndLabelChangesPreserveOperatorLabels(t *testing.T) {
	const repo = "/repos/org/repo"
	draft := issue{ID: 99, Number: 7, State: "open", Labels: []label{{Name: "operator"}, {Name: issues.Draft}}}
	createLabel := step{method: "POST", path: repo + "/labels", status: 201, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if b["name"] != issues.Draft {
			t.Fatal(b)
		}
	}}
	create := step{method: "POST", path: repo + "/issues", status: 201, reply: draft, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if b["title"] != "title" || b["body"] != "body" || fmt.Sprint(b["labels"]) != "[draft]" {
			t.Fatal(b)
		}
	}}
	edit := step{method: "PATCH", path: repo + "/issues/7", status: 200, reply: draft, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if _, ok := b["labels"]; ok {
			t.Fatal("overwrote operator labels")
		}
	}}
	ready := step{method: "POST", path: repo + "/issues/7/labels", status: 200, reply: []label{{Name: "operator"}, {Name: issues.Ready}}, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if fmt.Sprint(b["labels"]) != "[ai-ready]" {
			t.Fatal(b)
		}
	}}
	p := fixture(t, step{method: "GET", path: repo + "/labels/draft", status: 404}, createLabel, create, get(repo+"/issues/7", draft), edit, get(repo+"/labels/ai-ready", label{Name: issues.Ready}), ready, step{method: "DELETE", path: repo + "/issues/7/labels/draft", status: 200}, get(repo+"/issues/7", issue{ID: 99, Number: 7, State: "open", Labels: []label{{Name: "operator"}, {Name: issues.Ready}}}))
	i, err := p.Save(t.Context(), 17, 0, "title", "body", issues.Draft)
	if err != nil || !i.IsOpenDraft() {
		t.Fatal(i, err)
	}
	i, err = p.Save(t.Context(), 17, 7, "updated", "new body", issues.Ready)
	if err != nil || fmt.Sprint(i.Labels) != "[operator ai-ready]" {
		t.Fatal(i, err)
	}
}

func TestSplitPlanLinksAndCreatesVerifiedBranch(t *testing.T) {
	const repo = "/repos/org/repo"
	one := issue{ID: 107, Number: 7, State: "open"}
	two := issue{ID: 108, Number: 8, State: "open"}
	add := step{method: "POST", path: repo + "/issues/5/sub_issues", status: 201, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if b["sub_issue_id"] != float64(108) {
			t.Fatal(b)
		}
	}}
	branch := step{method: "POST", path: repo + "/git/refs", status: 201, check: func(t *testing.T, _ url.Values, b map[string]any) {
		if b["ref"] != "refs/heads/gomlin/plan-5" || b["sha"] != sha {
			t.Fatal(b)
		}
	}}
	p := fixture(t, get(repo+"/issues/5/sub_issues", []issue{one}), get(repo+"/issues/7", one), get(repo+"/issues/8", two), add, step{method: "GET", path: repo + "/git/ref/heads/gomlin/plan-5", status: 404}, get(repo+"/git/ref/heads/main", map[string]any{"object": map[string]string{"sha": sha}}), branch)
	if err := p.Link(t.Context(), 17, 5, []int64{7, 8}); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureBranch(t.Context(), 17, "gomlin/plan-5", "main"); err != nil {
		t.Fatal(err)
	}
}

func TestTrackedItemNotFound(t *testing.T) {
	for _, status := range []int{404, 401, 403, 500} {
		p := fixture(t, step{method: "GET", path: "/repos/org/repo/issues/9", status: status})
		_, err := p.Ticket(t.Context(), 17, 9)
		if errors.Is(err, issues.ErrNotFound) != (status == 404) {
			t.Fatalf("status %d: %v", status, err)
		}
	}
}
