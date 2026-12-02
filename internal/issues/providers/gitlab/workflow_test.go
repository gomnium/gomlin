package gitlab

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

func TestProviderEnrollsOnlyEnabledProjectsInTheConfiguredGroup(t *testing.T) {
	cfg, err := config.Load("../../../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects":
			fmt.Fprint(w, `[{"id":1,"path_with_namespace":"gomnium/gomlin","default_branch":"trunk","http_url_to_repo":"https://forge/gomlin.git","web_url":"https://forge/git/gomnium/gomlin/"},{"id":2,"path_with_namespace":"gomnium/off","default_branch":"main"},{"id":3,"path_with_namespace":"gomnium/unconfigured","default_branch":"main"},{"id":4,"path_with_namespace":"gomnium-other/repo","default_branch":"main"},{"id":5,"path_with_namespace":"gomnium/old","archived":true,"default_branch":"main"}]`)
		case "/api/v4/projects/1/repository/files/.gomlin.json":
			if r.URL.Query().Get("ref") != "trunk" {
				t.Error("not using default branch for enrollment")
			}
			json.NewEncoder(w).Encode(repositoryFilePayload([]byte(`{"version":1,"enabled":true,"verify_command":"make check"}`), ".gomlin.json"))
		case "/api/v4/projects/2/repository/files/.gomlin.json":
			json.NewEncoder(w).Encode(repositoryFilePayload([]byte(`{"version":1,"enabled":false}`), ".gomlin.json"))
		case "/api/v4/projects/3/repository/files/.gomlin.json":
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected URL %s", r.URL)
			http.NotFound(w, r)
		}
	})
	p := Provider{client: c, cfg: cfg}
	rows, err := p.Projects(t.Context(), cfg)
	if err != nil || len(rows) != 1 || rows[0].ID != 1 || rows[0].Clone != "https://forge/gomlin.git" || rows[0].Policy.Verify != "make check" || rows[0].Policy.Target != "trunk" {
		t.Fatalf("discovery %+v: %v", rows, err)
	}
	if row := rows[0]; row.IssueURLPrefix != "https://forge/git/gomnium/gomlin/-/issues/" ||
		row.MRURLPrefix != "https://forge/git/gomnium/gomlin/-/merge_requests/" {
		t.Fatalf("unexpected reference URL prefixes: %q and %q", row.IssueURLPrefix, row.MRURLPrefix)
	}
}

func TestProviderPublishesDraftWithoutReplacingUnrelatedLabels(t *testing.T) {
	for _, tc := range []struct {
		name, state, labels, label, method string
		id                                 int64
		want                               map[string]string
	}{
		{"create", "", "", issues.Draft, "POST", 0, map[string]string{"labels": "draft"}},
		{"edit", "opened", `["team","draft"]`, issues.Draft, "PUT", 7, map[string]string{"add_labels": "draft"}},
		{"queue", "opened", `["team","draft"]`, issues.Ready, "PUT", 7, map[string]string{"add_labels": "ai-ready", "remove_labels": "draft"}},
		{"closed", "closed", `["draft"]`, issues.Ready, "", 7, nil}, {"no draft", "opened", `["team"]`, issues.Ready, "", 7, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				path := "/api/v4/projects/3/issues"
				if tc.id != 0 {
					path += "/7"
				}
				if r.URL.Path != path {
					t.Error(r.URL.Path)
				}
				if r.Method == "GET" {
					fmt.Fprintf(w, `{"state":%q,"labels":%s}`, tc.state, tc.labels)
					return
				}
				writes++
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["title"] != "Title" || body["description"] != "Text" {
					t.Error(body)
				}
				delete(body, "title")
				delete(body, "description")
				if r.Method != tc.method || !reflect.DeepEqual(body, tc.want) {
					t.Errorf("write %s %+v", r.Method, body)
				}
				fmt.Fprint(w, `{"iid":7,"web_url":"https://forge/i/7"}`)
			})
			p := Provider{client: c}
			out, err := p.Save(t.Context(), 3, tc.id, "Title", "Text", tc.label)
			if tc.method == "" {
				if writes != 0 || err == nil {
					t.Errorf("changed invalid draft: %v", err)
				}
				return
			}
			if err != nil || writes != 1 || out.ID != 7 || out.URL != "https://forge/i/7" {
				t.Fatalf("publication %+v, writes %d, err %v", out, writes, err)
			}
		})
	}
}

func TestPipelineUsesLatestMatchingCandidateAndReturnsFailureToWorker(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/3/merge_requests/5/pipelines":
			fmt.Fprint(w, `[{"id":21,"sha":"old","status":"success"},{"id":19,"sha":"same","status":"failed"},{"id":18,"sha":"same","status":"success"}]`)
		case "/api/v4/projects/3/pipelines/19/jobs":
			if r.URL.Query().Get("scope[]") != "failed" {
				t.Error("missing failure filter")
			}
			fmt.Fprint(w, `[{"stage":"check","name":"tests","failure_reason":"script_failure","web_url":"https://forge/job/2"}]`)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	})
	p := Provider{client: c}
	if s, err := p.PipelineState(t.Context(), 3, 5, "fresh"); err != nil || s != "pending" {
		t.Fatalf("new candidate: %q %v", s, err)
	}
	if s, err := p.PipelineState(t.Context(), 3, 5, "old"); err != nil || s != "success" {
		t.Fatalf("old candidate: %q %v", s, err)
	}
	_, err := p.PipelineState(t.Context(), 3, 5, "same")
	if err == nil || !strings.Contains(err.Error(), "pipeline 19 failed on same") || !strings.Contains(err.Error(), "check / tests: script_failure") {
		t.Fatalf("missing repair evidence: %v", err)
	}
}

func TestProviderAdoptsOnlyTheExpectedMergeRequest(t *testing.T) {
	const path = "/api/v4/projects/3/merge_requests"
	const source = "gomlin/issue-7"
	for _, tc := range []struct {
		name, existing string
		create         bool
	}{{"new", "", true}, {"resume", "trunk", false}, {"wrong target", "other", false}} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			reply := map[string]any{"iid": 5, "source_project_id": 3, "sha": "candidate", "title": "Draft: Change", "draft": tc.create, "source_branch": source, "target_branch": "trunk", "state": "opened", "web_url": "https://forge/mr/5"}
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					t.Errorf("wrong endpoint: %s", r.URL)
				}
				switch r.Method {
				case "GET":
					if r.URL.Query().Get("source_branch") != source || r.URL.Query().Get("state") != "opened" {
						t.Errorf("incorrect adoption query: %v", r.URL.Query())
					}
					fork := map[string]any{"iid": 4, "source_project_id": 42, "source_branch": source, "target_branch": "trunk", "state": "opened"}
					if tc.create {
						fork["target_branch"] = "other"
						json.NewEncoder(w).Encode([]any{fork})
						return
					}
					reply["target_branch"] = tc.existing
					json.NewEncoder(w).Encode([]any{fork, reply})
				case "POST":
					writes++
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Error(err)
					}
					if payload["source_branch"] != source || payload["target_branch"] != "trunk" || payload["title"] != "Draft: Change" || payload["description"] != "Closes #7" {
						t.Error(payload)
					}
					json.NewEncoder(w).Encode(reply)
				default:
					t.Error(r.Method)
				}
			})
			p := Provider{client: c}
			mr, err := p.EnsureMR(t.Context(), 3, source, "trunk", "Change", "Closes #7")
			if tc.existing == "other" {
				if !errors.Is(err, issues.ErrMRTarget) || mr.ID != 5 || mr.Source != source || mr.Target != "other" || writes != 0 {
					t.Fatalf("adopted another target: %+v %v", mr, err)
				}
				return
			}
			if err != nil || mr.ID != 5 || mr.Source != source || mr.Target != "trunk" || mr.Head != "candidate" || mr.Draft != tc.create || (writes == 1) != tc.create || writes > 1 {
				t.Fatalf("MR %+v writes %d, %v", mr, writes, err)
			}
		})
	}
}

func TestSplitPlanResumesAfterUncertainBranchAndIssueLinkWrites(t *testing.T) {
	const branch = "gomlin/plan-8"
	const path = "/api/v4/projects/1"
	branchExists, linkExists := false, false
	branchWrites, linkWrites := 0, 0
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == path+"/repository/branches/"+branch:
			if !branchExists {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"name": branch})
		case r.Method == "POST" && r.URL.Path == path+"/repository/branches":
			var b map[string]string
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b["branch"] != branch || b["ref"] != "main" {
				t.Errorf("branch %v %v", b, err)
			}
			branchExists = true
			branchWrites++
			http.Error(w, "uncertain result", 500)
		case r.Method == "GET" && r.URL.Path == path+"/issues/8/links":
			links := []map[string]int{{"project_id": 1, "iid": 9}, {"project_id": 2, "iid": 10}}
			if linkExists {
				links = append(links, map[string]int{"project_id": 1, "iid": 10})
			}
			json.NewEncoder(w).Encode(links)
		case r.Method == "POST" && r.URL.Path == path+"/issues/8/links":
			var data struct {
				Project int    `json:"target_project_id"`
				Issue   int    `json:"target_issue_iid"`
				Type    string `json:"link_type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.Project != 1 || data.Issue != 10 || data.Type != "relates_to" {
				t.Errorf("unexpected link: %+v, %v", data, err)
			}
			linkExists = true
			linkWrites++
			http.Error(w, "uncertain result", 500)
		default:
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	p := Provider{client: c}
	for range 2 {
		if err := p.EnsureBranch(t.Context(), 1, branch, "main"); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.EnsureBranch(t.Context(), 1, "main", "main"); err == nil {
		t.Fatal("accepted final target as integration branch")
	}
	if err := p.Link(t.Context(), 1, 8, []int64{9, 10}); err == nil {
		t.Fatal("lost response should be reported")
	}
	if err := p.Link(t.Context(), 1, 8, []int64{9, 10}); err != nil {
		t.Fatal(err)
	}
	if branchWrites != 1 || linkWrites != 1 {
		t.Fatalf("duplicated branch or link %d %d", branchWrites, linkWrites)
	}
}

func TestPublicationMarkerOnlyRecoversOneIssueFromTheBot(t *testing.T) {
	const marker = "<!-- gomlin-plan:run:child-1 -->"
	for _, n := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/user":
					fmt.Fprint(w, `{"id":17}`)
				case "/api/v4/projects/1/issues":
					q := r.URL.Query()
					if q.Get("scope") != "all" || q.Get("state") != "all" || q.Get("author_id") != "17" || q.Get("search") != "run" {
						t.Errorf("lookup query: %v", q)
					}
					records := []map[string]any{{"iid": 2, "description": marker, "author": map[string]int{"id": 19}}, {"iid": 3, "description": "<!-- gomlin-plan:run:child-2 -->", "author": map[string]int{"id": 17}}}
					for i := range n {
						records = append(records, map[string]any{"iid": 4 + i, "description": marker, "author": map[string]int{"id": 17}})
					}
					json.NewEncoder(w).Encode(records)
				default:
					t.Error(r.URL.Path)
					http.NotFound(w, r)
				}
			})
			p := Provider{client: c}
			issue, found, err := p.FindMarker(t.Context(), 1, marker)
			if n == 2 {
				if err == nil || found {
					t.Fatal("ambiguous issue adoption")
				}
				return
			}
			if err != nil || found != (n == 1) || (found && issue.ID != 4) {
				t.Fatalf("found %+v %v %v", issue, found, err)
			}
		})
	}
}

func TestProviderRecoversAfterCredentialRotationAndDeliversOperatorAnswer(t *testing.T) {
	const issuePath = "/api/v4/projects/3/issues/7"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "new-test-token" {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v4/user":
			fmt.Fprint(w, `{"id":17}`)
		case r.Method == "GET" && r.URL.Path == issuePath:
			fmt.Fprint(w, `{"iid":7,"title":"Feature","description":"Spec","state":"opened","labels":["ai-needs-input","ui"]}`)
		case r.Method == "POST" && r.URL.Path == issuePath+"/notes":
			var data map[string]string
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["body"] != "Go ahead" {
				t.Errorf("comment: %v %v", data, err)
			}
			fmt.Fprint(w, `{"id":110}`)
		case r.Method == "GET" && r.URL.Path == issuePath+"/notes":
			fmt.Fprint(w, `[{"id":110,"body":"Go ahead","system":false,"author":{"id":9}},{"id":111,"system":true}]`)
		case r.Method == "PUT" && r.URL.Path == issuePath:
			var data map[string]string
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || !reflect.DeepEqual(data, map[string]string{"add_labels": issues.Continue, "remove_labels": issues.NeedsInput}) {
				t.Errorf("label mutation: %v %v", data, err)
			}
			fmt.Fprint(w, "{}")
		default:
			t.Error(r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var cfg config.Config
	cfg.GitLab.URL = srv.URL
	cfg.GitLab.TokenFile = filepath.Join(t.TempDir(), "token")
	setCredential := func(s string) {
		t.Helper()
		if err := os.WriteFile(cfg.GitLab.TokenFile, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setCredential("expired-test-token")
	p, err := NewProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p.client.http.Transport = srv.Client().Transport
	var login interface{ AuthenticationRequired() bool }
	if err = p.Check(t.Context()); !errors.As(err, &login) || !login.AuthenticationRequired() {
		t.Fatalf("expired credential not reported: %v", err)
	}
	setCredential("new-test-token")
	if err = p.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	issue, err := p.Ticket(t.Context(), 3, 7)
	if err != nil || issue.ID != 7 || issue.Body != "Spec" {
		t.Fatalf("ticket: %+v %v", issue, err)
	}
	cursor, err := p.Comment(t.Context(), 3, 7, "Go ahead")
	if err != nil || cursor != 110 {
		t.Fatalf("answer cursor %d %v", cursor, err)
	}
	notes, err := p.NotesFor(t.Context(), 3, 7)
	if err != nil || len(notes) != 2 || notes[0].Author != 9 || notes[0].Body != "Go ahead" || !notes[1].System {
		t.Fatalf("notes %+v %v", notes, err)
	}
	if err := p.Labels(t.Context(), 3, 7, issues.Continue, []string{issues.NeedsInput}); err != nil {
		t.Fatal(err)
	}
}

func TestProviderReportsSquashMergeStateAndTarget(t *testing.T) {
	client, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/45/merge_requests/86" || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"iid":86,"state":"merged","target_branch":"main","source_branch":"gomlin/issue-74","sha":"old-candidate","squash":true,"squash_commit_sha":"a1b8ecc"}`)
	})
	p := Provider{client: client}
	mr, err := p.GetMR(t.Context(), 45, 86)
	if err != nil || mr.ID != 86 || mr.State != "merged" || mr.Target != "main" || mr.Head != "old-candidate" {
		t.Fatalf("squash merge = %+v, %v", mr, err)
	}
}

func TestProviderOnlyPromotesTheExpectedOpenCandidate(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		changeBefore, changeDuring bool
		wantWrites                 int
	}{
		{"same candidate", false, false, 1},
		{"changed before update", true, false, 0},
		{"changed during update", false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const original = "[WIP] Operator title"
			const description = "Operator description"
			current := MergeRequest{IID: 8, Title: original, Draft: true, Description: description, State: "opened", SourceBranch: "source", TargetBranch: "main", SHA: "verified"}
			if tc.changeBefore {
				current.SHA = "new"
			}
			writes := 0
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					writes++
					var payload map[string]string
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload) != 1 {
						t.Errorf("title update = %v, %v", payload, err)
					}
					current.Title = payload["title"]
					current.Draft = draftPrefix.MatchString(current.Title)
					if tc.changeDuring && writes == 1 {
						current.SHA = "new"
					}
				}
				json.NewEncoder(w).Encode(current)
			})
			p := Provider{client: c}
			expected := issues.MR{ID: 8, Source: "source", Target: "main", Head: "verified"}
			err := p.SetMRDraft(t.Context(), 17, expected, false)
			got, readErr := p.client.MergeRequest(t.Context(), 17, 8)
			wantTitle := "Operator title"
			if tc.changeBefore {
				wantTitle = original
			} else if tc.changeDuring {
				wantTitle = "Draft: Operator title"
			}
			if (err != nil) != (tc.changeBefore || tc.changeDuring) || readErr != nil ||
				got.Title != wantTitle || got.Description != description || writes != tc.wantWrites {
				t.Fatalf("MR = %+v, writes = %d, errors = %v / %v", got, writes, err, readErr)
			}
		})
	}
}

func TestChildIssueReopenedSinceMerge(t *testing.T) {
	for _, tc := range []struct {
		name, secondPage string
		wantReopened     bool
		wantError        bool
	}{
		{name: "only reopened before merge", secondPage: `[{"state":"reopened","created_at":"2026-01-01T12:00:00Z"}]`},
		{name: "opened after merge", secondPage: `[{"state":"closed","created_at":"2026-01-03T00:00:00Z"},{"state":"opened","created_at":"2026-01-04T00:00:00Z"}]`, wantReopened: true},
		{name: "reopened after merge", secondPage: `[{"state":"closed","created_at":"2026-01-03T00:00:00Z"},{"state":"reopened","created_at":"2026-01-04T00:00:00Z"}]`, wantReopened: true},
		{name: "history unavailable", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v4/projects/9/merge_requests/17":
					fmt.Fprint(w, `{"iid":17,"state":"merged","merged_at":"2026-01-02T00:00:00Z"}`)
				case "/api/v4/projects/9/issues/2/resource_state_events":
					switch r.URL.Query().Get("page") {
					case "1":
						w.Header().Set("X-Next-Page", "2")
						fmt.Fprint(w, `[{"state":"opened","created_at":"2026-01-01T00:00:00Z"}]`)
					case "2":
						if tc.wantError {
							http.Error(w, "history unavailable", http.StatusServiceUnavailable)
							return
						}
						fmt.Fprint(w, tc.secondPage)
					default:
						t.Errorf("unexpected page in %s", r.URL)
						http.NotFound(w, r)
					}
				default:
					t.Errorf("unexpected URL %s", r.URL)
					http.NotFound(w, r)
				}
			})
			p := Provider{client: c}
			reopened, err := p.ChildIssueReopened(t.Context(), 9, 2, 17)
			if reopened != tc.wantReopened || (err != nil) != tc.wantError {
				t.Fatalf("reopened = %v, error = %v", reopened, err)
			}
		})
	}
}
