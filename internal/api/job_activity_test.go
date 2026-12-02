package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/activity"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/engine"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

func TestActivityRequiresOperatorAndHandlesInactiveTicket(t *testing.T) {
	h := New(&engine.Engine{}, nil, "fixture")
	for _, tc := range []struct {
		id, token string
		status    int
	}{
		{"4", "", 401}, {"bad", "fixture", 400}, {"4", "fixture", 200},
	} {
		r := httptest.NewRequest("GET", "/v1/jobs/"+tc.id+"/activity", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

type activityForge struct {
	draftForge
	project issues.Project
}

func (f activityForge) Projects(context.Context, config.Config) ([]issues.Project, error) {
	return []issues.Project{f.project}, nil
}

func (activityForge) Ticket(context.Context, int64, int64) (issues.Ticket, error) {
	return issues.Ticket{ID: 79, Title: "Live context", State: "opened", Labels: []string{issues.Ready}}, nil
}

func (f activityForge) Tickets(ctx context.Context, _ int64, label string) ([]issues.Ticket, error) {
	if label != issues.Ready {
		return nil, nil
	}
	ticket, err := f.Ticket(ctx, f.project.ID, 79)
	return []issues.Ticket{ticket}, err
}

func (activityForge) Labels(context.Context, int64, int64, string, []string) error { return nil }

func TestJobActivityReportsACPContextPerAgent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// The scheduler uses the default transport for its background price refresh.
	// Restore it after the engine has stopped and joined its goroutines.
	transport := http.DefaultTransport
	http.DefaultTransport = &http.Transport{Proxy: func(r *http.Request) (*url.URL, error) {
		return nil, fmt.Errorf("network disabled in activity test: %s", r.URL.Host)
	}}
	t.Cleanup(func() { http.DefaultTransport = transport })
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "start"},
	} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	policy := config.Policy{Target: "main", MaxTickets: 1, MaxRunners: 1, Workflow: []string{"dev"}, Roles: map[string]config.Role{
		"dev": {Kind: "developer", Agent: "fixture"},
	}}
	cfg := config.Config{StateDir: t.TempDir(), MaxTickets: 1, MaxRunners: 1, PollSeconds: 1, Policy: policy,
		Profiles: map[string]config.Profile{"fixture": {
			Provider: "local", ContextWarning: 140000,
			Command: []string{exe, "-test.run=^TestActivityACPFixture$", "--", "activity-acp"},
		}},
	}
	f := &activityForge{project: issues.Project{ID: 45, Name: "fixture", Clone: repo, Branch: "main", Policy: policy}}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := engine.New(ctx, cfg, f, db)
	if err != nil {
		t.Fatal(err)
	}
	e.Start()
	defer func() {
		cancel()
		e.Wait()
	}()
	h := New(e, nil, "fixture")
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	var snapshot activity.Snapshot
	for ctx.Err() == nil {
		jobs, err := e.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if jobs.Error != "" {
			t.Fatal(jobs.Error)
		}
		if len(jobs.Jobs) > 0 && jobs.Jobs[0].Live != nil {
			r := httptest.NewRequest("GET", fmt.Sprintf("/v1/jobs/%d/activity", jobs.Jobs[0].ID), nil)
			r.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			snapshot = activity.Snapshot{}
			if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Agents) == 2 && snapshot.Agents[1].Context != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	if len(snapshot.Agents) != 2 || snapshot.ContextWarningTokens != 140000 {
		t.Fatalf("last snapshot %+v", snapshot)
	}
	for i, want := range []activity.Context{{Used: 82700, Size: 475000}, {Used: 150000, Size: 200000}} {
		if got := snapshot.Agents[i].Context; got == nil || *got != want {
			t.Errorf("agent %q context = %+v, want %+v", snapshot.Agents[i].ID, got, want)
		}
	}
}

func TestActivityACPFixture(t *testing.T) {
	if os.Args[len(os.Args)-1] != "activity-acp" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	send := func(id string, update map[string]any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": update}})
	}
	for scan.Scan() {
		var call struct {
			ID     json.RawMessage
			Method string
		}
		if err := json.Unmarshal(scan.Bytes(), &call); err != nil {
			os.Exit(2)
		}
		result := map[string]any{}
		switch call.Method {
		case "initialize":
			result["protocolVersion"] = 1
		case "session/new":
			result["sessionId"] = "root"
		case "session/prompt":
			send("root", map[string]any{"sessionUpdate": "subagent_update", "sessionId": "child"})
			send("root", map[string]any{"sessionUpdate": "usage_update", "used": 1, "size": 475000})
			send("root", map[string]any{"sessionUpdate": "usage_update", "used": 82700, "size": 475000})
			send("root", map[string]any{"sessionUpdate": "usage_update", "used": -1, "size": 475000})
			send("child", map[string]any{"sessionUpdate": "usage_update", "used": 150000, "size": 200000})
			continue // Keep the turn live until the test cancels it.
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	}
	os.Exit(0)
}
