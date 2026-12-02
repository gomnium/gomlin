package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/issues"
)

func clientFor(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	c, err := New(s.URL, "test-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func TestRejectInvalidURLsAndInsecureDefaults(t *testing.T) {
	for _, raw := range []string{"", "example.com", "http://example.com", "ftp://example.com", "https://user:secret@example.com", "https://example.com?token=secret", "https://example.com/#frag"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := New(raw, "secret", false); err == nil {
				t.Fatal("accepted invalid or insecure URL")
			}
		})
	}
	if _, err := New("https://gitlab.example", "", false); err == nil {
		t.Fatal("accepted empty token")
	}
}

func TestIssuesPaginateAndPreserveBasePath(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/gitlab/api/v4/projects/17/issues" || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("PRIVATE-TOKEN") != "test-secret" {
			t.Error("missing token header")
		}
		if r.URL.Query().Get("labels") != "ai-ready" || r.URL.Query().Get("state") != "opened" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("incorrect query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprint(w, `[{"iid":11,"title":"first","author":{"id":5,"username":"pat"},"labels":["ai-ready"]}]`)
		case "2":
			w.Header().Set("X-Next-Page", "")
			fmt.Fprint(w, `[{"iid":12,"title":"second"}]`)
		default:
			t.Error("unexpected page")
			http.Error(w, "unexpected page", 400)
		}
	}))
	defer s.Close()
	c, err := New(s.URL+"/gitlab/", "test-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := c.Issues(context.Background(), 17, "ai-ready")
	if err != nil || len(issues) != 2 || issues[0].Author.Username != "pat" || issues[1].IID != 12 || requests.Load() != 2 {
		t.Fatalf("pagination result: %+v, %v; requests=%d", issues, err, requests.Load())
	}
}

func TestSetStageOnlyAddsAndRemovesWorkflowLabels(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v4/projects/17/issues/2" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["add_labels"] != "ai-reviewing" || body["remove_labels"] != "ai-ready,ai-developing" || len(body) != 2 {
			t.Errorf("mutation would replace or corrupt labels: %#v", body)
		}
		fmt.Fprint(w, `{}`)
	})
	if err := c.SetStage(context.Background(), 17, 2, "ai-reviewing", []string{"ai-ready", "ai-developing", "ai-reviewing"}); err != nil {
		t.Fatal(err)
	}
}

func TestRedirectNeverSendsTokenToRedirectTarget(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		fmt.Fprint(w, `{"id":3}`)
	}))
	defer target.Close()
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/leak", http.StatusFound)
	})
	_, err := c.User(context.Background())
	if err == nil || reached.Load() {
		t.Fatalf("redirect was not refused: err=%v reached=%v", err, reached.Load())
	}
}

func TestGETRetriesTransientStatusButMutationDoesNot(t *testing.T) {
	var gets, posts atomic.Int32
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if gets.Add(1) < 3 {
				http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `{"id":7,"username":"bot"}`)
			return
		}
		posts.Add(1)
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	})
	u, err := c.User(context.Background())
	if err != nil || u.ID != 7 || gets.Load() != 3 {
		t.Fatalf("GET retry result: %+v, %v, requests=%d", u, err, gets.Load())
	}
	err = c.AddNote(context.Background(), 17, 2, "hello")
	if err == nil || posts.Load() != 1 {
		t.Fatalf("mutation retried or returned success: %v, requests=%d", err, posts.Load())
	}
}

func TestTrackedLookupDistinguishesMissingFromProviderFailure(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		err := &HTTPError{StatusCode: status}
		if errors.Is(err, issues.ErrNotFound) != (status == http.StatusNotFound) {
			t.Fatalf("unexpected missing-item classification for status %d", status)
		}
	}
}

func TestHTTPErrorDoesNotIncludeResponseSecrets(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "test-secret echoed by the server", http.StatusNotFound)
	})
	_, err := c.Project(context.Background(), 17)
	var apiErr *HTTPError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || !IsNotFound(err) || !errors.Is(err, issues.ErrNotFound) || strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("unsafe or incorrect error: %v", err)
	}
}

func TestCancellationStopsRetryWait(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "busy", http.StatusTooManyRequests)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.User(ctx)
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("request did not remain bounded: %v", err)
	}
}

func TestInterruptedSuccessResponseIsTransient(t *testing.T) {
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10000")
		_, _ = w.Write([]byte("["))
	})
	_, err := c.Notes(context.Background(), 45, 48)
	if !IsTransient(err) {
		t.Fatalf("short response body must preserve a pending decision: %v", err)
	}
}
