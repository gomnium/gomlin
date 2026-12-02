package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/engine"
	"github.com/gomnium/gomlin/internal/issues"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatusAuthenticationAndJSONValidation(t *testing.T) {
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(t.Name())))
	h := New(nil, nil, token)
	for _, tc := range []struct {
		path, method, auth, body string
		want                     int
	}{
		{"/v1/status", "GET", "", "", 401}, {"/v1/status", "GET", "Bearer bogus", "", 401}, {"/v1/status", "GET", "Bearer " + token, "", 200},
		{"/v1/sessions", "POST", "Bearer " + token, `{"project":2,"secret":1}`, 400},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", tc.auth)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != tc.want {
			t.Fatalf("%s returned %d: %s", tc.path, out.Code, out.Body.String())
		}
	}
}

type draftForge struct {
	issues.Provider
	closed [][2]int64
}

func (*draftForge) Check(context.Context) error { return nil }
func (*draftForge) Projects(context.Context, config.Config) ([]issues.Project, error) {
	return []issues.Project{{ID: 45}}, nil
}
func (*draftForge) Ticket(_ context.Context, pid, iid int64) (issues.Ticket, error) {
	t := issues.Ticket{ID: iid, State: "opened", Labels: []string{issues.Draft}}
	switch iid {
	case 73:
		t.State = "closed"
	case 74:
		t.Labels = append(t.Labels, issues.Ready)
	case 75:
		t.Labels = nil
	}
	return t, nil
}
func (f *draftForge) CloseTicket(_ context.Context, pid, iid int64) error {
	f.closed = append(f.closed, [2]int64{pid, iid})
	return nil
}

func TestClosingDraftRequiresEnrolledProjectAndOperator(t *testing.T) {
	f := new(draftForge)
	e, err := engine.New(t.Context(), config.Config{StateDir: t.TempDir()}, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := New(e, engine.NewPlanner(e), "fixture")
	for _, tc := range []struct {
		path, auth string
		status     int
	}{
		{"/v1/projects/45/drafts/72/close", "", 401},
		{"/v1/projects/46/drafts/72/close", "Bearer fixture", 409},
		{"/v1/projects/45/drafts/0/close", "Bearer fixture", 400},
		{"/v1/projects/45/drafts/73/close", "Bearer fixture", 409},
		{"/v1/projects/45/drafts/74/close", "Bearer fixture", 409},
		{"/v1/projects/45/drafts/75/close", "Bearer fixture", 409},
		{"/v1/projects/45/drafts/72/close", "Bearer fixture", 200},
	} {
		req := httptest.NewRequest("POST", tc.path, nil)
		req.Header.Set("Authorization", tc.auth)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != tc.status {
			t.Fatalf("%s: %s", tc.path, out.Body.String())
		}
	}
	if len(f.closed) != 1 || f.closed[0] != [2]int64{45, 72} {
		t.Fatal(f.closed)
	}
}
