package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/engine"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/protocol"
)

type actionForge struct {
	draftForge
	writes      []string
	mrState     string
	rejectLabel bool
}

func (f *actionForge) GetMR(context.Context, int64, int64) (issues.MR, error) {
	return issues.MR{State: f.mrState}, nil
}
func (f *actionForge) ReopenTicket(_ context.Context, p, i int64) error {
	f.writes = append(f.writes, fmt.Sprintf("reopen %d/%d", p, i))
	return nil
}
func (f *actionForge) Comment(_ context.Context, p, i int64, text string) (int64, error) {
	f.writes = append(f.writes, fmt.Sprintf("comment %d/%d %s", p, i, text))
	return 1, nil
}
func (f *actionForge) Labels(_ context.Context, p, i int64, label string, _ []string) error {
	f.writes = append(f.writes, fmt.Sprintf("label %d/%d %s", p, i, label))
	if f.rejectLabel {
		return errors.New("provider unavailable")
	}
	return nil
}

func TestJobFeedbackThroughOperatorAPI(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := model.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := new(actionForge)
	e, err := engine.New(ctx, config.Config{StateDir: dir}, f, db)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(e, engine.NewPlanner(e), "test-token"))
	defer srv.Close()
	cli, err := client.New(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	job := model.Run{TicketKey: "45/73", ProjectID: 45, IssueID: 73, Title: "Operator input", MergeRequest: 9}
	job.Status = engine.Waiting
	if err = job.Create(ctx, db.Client); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action, status, mr, text string
		reject                   bool
		want                     []string
		msg                      string
	}{
		{"answer", engine.Waiting, "opened", "use blue", false, []string{"comment 45/73 use blue", "label 45/73 ai-continue"}, ""},
		{"answer", engine.Ready, "opened", "hello", false, nil, "not waiting"},
		{"changes", engine.Ready, "merged", "please fix", false, nil, "no longer open"},
		{"changes", engine.Ready, "opened", "please fix", false, []string{"reopen 45/73", "comment 45/73 please fix", "label 45/73 ai-changes-requested"}, ""},
		{"changes", engine.Blocked, "opened", "adjust", true, []string{"reopen 45/73", "comment 45/73 adjust", "label 45/73 ai-changes-requested"}, "feedback saved; apply ai-changes-requested"},
		{"changes", engine.Running, "opened", "change", false, nil, "not ready"},
		{"answer", engine.Waiting, "opened", "  ", false, nil, "feedback is required"},
	} {
		f.writes = nil
		f.mrState = tc.mr
		f.rejectLabel = tc.reject
		job.Status = tc.status
		if err = job.Update(ctx, db.Client); err != nil {
			t.Fatal(err)
		}
		err = cli.JSON(ctx, "POST", "jobs/"+strconv.Itoa(job.ID)+"/"+tc.action, map[string]string{"text": tc.text}, nil)
		if (err == nil) != (tc.msg == "") || err != nil && !strings.Contains(err.Error(), tc.msg) || !slices.Equal(f.writes, tc.want) {
			t.Errorf("%s %s: writes=%v err=%v", tc.action, tc.status, f.writes, err)
		}
	}
	var overview protocol.Overview
	if err = cli.JSON(ctx, "GET", "overview", nil, &overview); err != nil || len(overview.Jobs) != 1 || overview.Jobs[0].ID != job.ID || overview.ReservedRunners != 1 {
		t.Fatalf("overview %+v: %v", overview, err)
	}
	var projects []issues.Project
	if err = cli.JSON(ctx, "GET", "projects", nil, &projects); err != nil || len(projects) != 1 || projects[0].ID != 45 {
		t.Fatalf("projects %+v: %v", projects, err)
	}
	for _, tc := range []struct {
		method, path string
		input        any
		msg          string
	}{
		{"POST", "sessions", map[string]int{"project": 999}, "not enrolled"},
		{"GET", "sessions/gone", nil, "unknown planner session"},
		{"POST", "sessions/gone/messages", map[string]string{"text": "?"}, "unknown planner session"},
		{"POST", "sessions/gone/save", map[string]string{"action": "draft"}, "unknown planner session"},
		{"DELETE", "sessions/gone", nil, ""},
	} {
		err = cli.JSON(ctx, tc.method, tc.path, tc.input, nil)
		if (err == nil) != (tc.msg == "") || err != nil && !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s %s: %v", tc.method, tc.path, err)
		}
	}
}
