package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/issues"
)

func TestChildMergesOnlyReviewedSourceIntoIntegrationBranch(t *testing.T) {
	sha := strings.Repeat("a", 40)
	target := "main"
	writes := 0
	mergeStatus := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "fixture" {
			t.Error("missing credential")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/projects/9":
			fmt.Fprint(w, `{"id":9,"default_branch":"main"}`)
		case "/api/v4/projects/9/merge_requests/4":
			fmt.Fprintf(w, `{"iid":4,"state":"opened","source_branch":"gomlin/issue-3","target_branch":%q,"sha":%q}`, target, sha)
		case "/api/v4/projects/9/merge_requests/4/merge":
			writes++
			w.WriteHeader(mergeStatus)
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, "fixture", true)
	if err != nil {
		t.Fatal(err)
	}
	p := Provider{client: c}
	if err = p.MergeChild(context.Background(), 9, 4, 2, sha, "main"); err == nil || writes != 0 {
		t.Fatal("accepted main")
	}
	target = "gomlin/plan-2"
	if err = p.MergeChild(context.Background(), 9, 4, 2, strings.Repeat("b", 40), "main"); err == nil || writes != 0 {
		t.Fatal("accepted stale candidate")
	}
	if err = p.MergeChild(context.Background(), 9, 4, 2, sha, "main"); err != nil || writes != 1 {
		t.Fatalf("reviewed child: %v; writes %d", err, writes)
	}
	for _, tc := range []struct {
		status int
		retry  bool
	}{
		{http.StatusMethodNotAllowed, false},
		{http.StatusServiceUnavailable, true},
	} {
		mergeStatus = tc.status
		err := p.MergeChild(t.Context(), 9, 4, 2, sha, "main")
		var apiErr *HTTPError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status || errors.Is(err, issues.ErrChildMergeRetry) != tc.retry {
			t.Errorf("merge HTTP %d: got %v, want retry=%v", tc.status, err, tc.retry)
		}
	}
}

func TestClosedDraftReturnsToPickerAfterReopening(t *testing.T) {
	state := "opened"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/9/issues":
			q := r.URL.Query()
			if q.Get("state") != "opened" || q.Get("labels") != "draft" {
				t.Errorf("unexpected draft list filter: %s", r.URL.RawQuery)
			}
			if state == "opened" {
				fmt.Fprint(w, `[{"iid":72,"state":"opened","title":"Saved request","labels":["draft","team"]}]`)
			} else {
				fmt.Fprint(w, `[]`)
			}
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/9/issues/72":
			var data map[string]string
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Error(err)
			}
			if len(data) != 1 {
				t.Errorf("changed more than issue state: %v", data)
			}
			switch data["state_event"] {
			case "close":
				state = "closed"
			case "reopen":
				state = "opened"
			default:
				t.Errorf("unexpected state event: %v", data)
			}
			fmt.Fprint(w, "{}")
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := New(server.URL, "test", true)
	if err != nil {
		t.Fatal(err)
	}
	p := Provider{client: c}
	checkList := func(open bool) {
		t.Helper()
		rows, err := p.Tickets(t.Context(), 9, "draft")
		if err != nil {
			t.Fatal(err)
		}
		if open && (len(rows) != 1 || rows[0].ID != 72 || !rows[0].IsOpenDraft()) || !open && len(rows) != 0 {
			t.Fatalf("expected open=%v, got %v", open, rows)
		}
	}
	checkList(true)
	if err := p.CloseTicket(t.Context(), 9, 72); err != nil {
		t.Fatal(err)
	}
	checkList(false)
	if err := p.ReopenTicket(t.Context(), 9, 72); err != nil {
		t.Fatal(err)
	}
	checkList(true)
}
