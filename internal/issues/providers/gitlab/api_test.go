package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBranchNamesAreEscapedAsOnePathParameter(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/projects/17/repository/branches/feature%2Fissue-2" {
			t.Errorf("incorrect branch encoding: %s", r.URL.EscapedPath())
		}
		fmt.Fprint(w, `{"name":"feature/issue-2","protected":true,"commit":{"id":"abc"}}`)
	})
	b, err := c.Branch(context.Background(), 17, "feature/issue-2")
	if err != nil || b.Commit.ID != "abc" || !b.Protected {
		t.Fatalf("incorrect branch: %+v, %v", b, err)
	}
}

func TestMRCreationKeepsDescriptionAndBranchNames(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v4/projects/17/merge_requests" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["source_branch"] != "ai/issue-2" || body["target_branch"] != "main" || body["title"] != "Draft: Fix" || body["description"] != "Summary\n\nCloses #2" {
			t.Errorf("incorrect MR payload: %#v", body)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"iid":8,"source_branch":"ai/issue-2","target_branch":"main","sha":"abc","web_url":"https://gitlab.example/gomnium/gomlin/-/merge_requests/8"}`)
	})
	mr, err := c.CreateMergeRequest(context.Background(), 17, "ai/issue-2", "main", "Draft: Fix", "Summary\n\nCloses #2")
	if err != nil || mr.IID != 8 || mr.SHA != "abc" {
		t.Fatalf("incorrect MR response: %+v, %v", mr, err)
	}
}

func TestSetDraftPreservesTitleAndDoesNotMutateAnAlreadyDraftMR(t *testing.T) {
	for _, tc := range []struct {
		name, original, want string
		draft                bool
	}{
		{"make-ready", "Draft: Fix a bug", "Fix a bug", false},
		{"make-draft", "Fix a bug", "Draft: Fix a bug", true},
		{"already-draft", "Draft: Fix a bug", "", true},
		{"legacy-wip", "[WIP] Fix a bug", "Fix a bug", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var updates atomic.Int32
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					json.NewEncoder(w).Encode(MergeRequest{IID: 8, Title: tc.original, Draft: draftPrefix.MatchString(tc.original)})
					return
				}
				updates.Add(1)
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if len(body) != 1 || body["title"] != tc.want {
					t.Errorf("incorrect draft change: %#v", body)
				}
				json.NewEncoder(w).Encode(MergeRequest{Draft: tc.draft})
			})
			if err := c.SetDraft(context.Background(), 17, 8, tc.draft); err != nil {
				t.Fatal(err)
			}
			wantUpdates := int32(1)
			if tc.want == "" {
				wantUpdates = 0
			}
			if updates.Load() != wantUpdates {
				t.Fatalf("updates=%d want=%d", updates.Load(), wantUpdates)
			}
		})
	}
}

func TestCollectionsAndDetailsDecodeAtAPIBoundary(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/17/issues/2":
			fmt.Fprint(w, `{"iid":2,"state":"opened","updated_at":"2026-11-10T12:00:00Z"}`)
		case "/api/v4/projects/17/issues/2/notes":
			if r.URL.Query().Get("sort") != "asc" {
				t.Error("notes not ordered oldest first")
			}
			fmt.Fprint(w, `[{"id":3,"body":"go ahead","author":{"id":4},"system":false}]`)
		case "/api/v4/projects/17/merge_requests":
			if r.URL.Query().Get("source_branch") != "ai/issue-2" || r.URL.Query().Get("state") != "opened" {
				t.Error("MR search not scoped to open source branch")
			}
			fmt.Fprint(w, `[{"iid":8,"source_branch":"ai/issue-2","target_branch":"main","sha":"abc"}]`)
		case "/api/v4/projects/17/merge_requests/8/pipelines":
			fmt.Fprint(w, `[{"id":12,"sha":"abc","status":"success"}]`)
		case "/api/v4/projects/17/pipelines/12":
			fmt.Fprint(w, `{"id":12,"sha":"abc","status":"success","source":"merge_request_event","web_url":"https://gitlab.example/pipeline/12"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	issue, err := c.Issue(ctx, 17, 2)
	if err != nil || issue.IID != 2 || issue.UpdatedAt == "" {
		t.Fatalf("issue: %+v, %v", issue, err)
	}
	notes, err := c.Notes(ctx, 17, 2)
	if err != nil || len(notes) != 1 || notes[0].Author.ID != 4 {
		t.Fatalf("notes: %+v, %v", notes, err)
	}
	mrs, err := c.MergeRequests(ctx, 17, "ai/issue-2")
	if err != nil || len(mrs) != 1 || mrs[0].IID != 8 {
		t.Fatalf("MRs: %+v, %v", mrs, err)
	}
	pipelines, err := c.MRPipelines(ctx, 17, 8)
	if err != nil || len(pipelines) != 1 || pipelines[0].ID != 12 {
		t.Fatalf("pipelines: %+v, %v", pipelines, err)
	}
	pipeline, err := c.Pipeline(ctx, 17, 12)
	if err != nil || pipeline.Source != "merge_request_event" || pipeline.SHA != "abc" {
		t.Fatalf("pipeline: %+v, %v", pipeline, err)
	}
}

func TestMalformedOrOversizedResponsesFail(t *testing.T) {
	for _, body := range []string{`not-json`, strings.Repeat("x", maxResponseBytes+1)} {
		c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, body)
		})
		if _, err := c.User(context.Background()); err == nil {
			t.Fatal("accepted malformed or oversized API response")
		}
	}
}

func TestPaginationCannotLoopOrRedirectCollectionRequests(t *testing.T) {
	var requests atomic.Int32
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", `<https://untrusted.invalid/steal?page=2>; rel="next"`)
			fmt.Fprint(w, `[{"iid":1}]`)
			return
		}
		w.Header().Set("X-Next-Page", "2")
		fmt.Fprint(w, `[{"iid":2}]`)
	})
	_, err := c.Issues(context.Background(), 17, "ai-ready")
	if err == nil || requests.Load() != 2 {
		t.Fatalf("pagination was not bounded on the original API: requests=%d err=%v", requests.Load(), err)
	}
}
