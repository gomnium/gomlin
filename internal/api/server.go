// Package api is the only boundary used by operator clients.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/engine"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/planner"
	"github.com/gomnium/gomnium/orm"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type handler func(context.Context, *http.Request) (any, error)
type invalid struct{ error }

func number(r *http.Request, key string) (int64, error) {
	v, e := strconv.ParseInt(r.PathValue(key), 10, 64)
	if e != nil || v < 1 {
		return 0, invalid{fmt.Errorf("invalid %s", key)}
	}
	return v, nil
}
func body[T any](r *http.Request) (T, error) {
	var v T
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(&v); e != nil {
		return v, invalid{e}
	}
	if d.Decode(new(any)) != io.EOF {
		return v, invalid{errors.New("expected one JSON object")}
	}
	return v, nil
}
func New(e *engine.Engine, p *engine.Planner, token string) http.Handler {
	mux := http.NewServeMux()
	route := func(pattern string, h handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			v, err := h(r.Context(), r)
			if err != nil {
				status := http.StatusConflict
				var bad invalid
				if errors.As(err, &bad) {
					status = 400
				}
				w.WriteHeader(status)
				v = map[string]string{"error": err.Error()}
			}
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	route("GET /v1/status", func(context.Context, *http.Request) (any, error) { return buildinfo.Current(), nil })
	route("GET /v1/overview", func(ctx context.Context, _ *http.Request) (any, error) { return e.Overview(ctx) })
	route("POST /v1/workers/{task}", func(_ context.Context, r *http.Request) (any, error) {
		in, err := body[struct {
			Project int64
			Input   string
		}](r)
		if err != nil {
			return nil, err
		}
		if err = e.StartWorker(r.PathValue("task"), in.Project, in.Input); err != nil {
			return nil, err
		}
		return map[string]string{"status": "started"}, nil
	})
	route("GET /v1/workers/{task}", func(_ context.Context, r *http.Request) (any, error) {
		var pid int64
		if raw := r.URL.Query().Get("project"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 {
				return nil, invalid{errors.New("invalid project")}
			}
			pid = n
		}
		return e.WorkerStatus(r.PathValue("task"), pid)
	})
	route("GET /v1/skills", func(context.Context, *http.Request) (any, error) { return e.SkillNames(), nil })
	route("GET /v1/projects", func(context.Context, *http.Request) (any, error) { return e.Projects(), nil })
	route("GET /v1/projects/{project}/drafts", func(ctx context.Context, r *http.Request) (any, error) {
		id, err := number(r, "project")
		if err != nil {
			return nil, err
		}
		if _, err = e.Project(id); err != nil {
			return nil, err
		}
		drafts, err := e.Forge.Tickets(ctx, id, issues.Draft)
		for i := range drafts {
			t := &drafts[i]
			if t.Title == "You" || t.Title == "Planner" || t.Title == "" {
				t.Title = planner.DraftTitle(t.Title, "", "", t.Body)
			}
		}
		return drafts, err
	})
	route("POST /v1/projects/{project}/drafts/{draft}/close", func(ctx context.Context, r *http.Request) (any, error) {
		project, err := number(r, "project")
		if err != nil {
			return nil, err
		}
		draft, err := number(r, "draft")
		if err != nil {
			return nil, err
		}
		return nil, p.CloseDraft(ctx, project, draft)
	})
	route("POST /v1/sessions", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := body[struct{ Project, Draft int64 }](r)
		if err != nil {
			return nil, err
		}
		return p.Open(ctx, in.Project, in.Draft)
	})
	route("GET /v1/sessions/{session}", func(_ context.Context, r *http.Request) (any, error) { return p.Get(r.PathValue("session")) })
	route("DELETE /v1/sessions/{session}", func(_ context.Context, r *http.Request) (any, error) { return nil, p.Close(r.PathValue("session")) })
	route("POST /v1/sessions/{session}/messages", func(_ context.Context, r *http.Request) (any, error) {
		in, err := body[struct{ Text, Task string }](r)
		if err != nil {
			return nil, err
		}
		return nil, p.SendTask(r.PathValue("session"), in.Text, in.Task)
	})
	route("POST /v1/sessions/{session}/save", func(ctx context.Context, r *http.Request) (any, error) {
		in, err := body[struct{ Action, Text string }](r)
		if err != nil {
			return nil, err
		}
		return p.Save(ctx, r.PathValue("session"), in.Action, in.Text)
	})
	route("GET /v1/jobs/{job}/activity", func(_ context.Context, r *http.Request) (any, error) {
		id, err := number(r, "job")
		if err != nil {
			return nil, err
		}
		return e.JobActivity(int(id)), nil
	})
	route("POST /v1/jobs/{job}/{action}", func(ctx context.Context, r *http.Request) (any, error) {
		id, err := number(r, "job")
		if err != nil {
			return nil, err
		}
		if r.PathValue("action") == "retry-review" {
			return nil, e.RetryReview(ctx, int(id))
		}
		in, err := body[struct{ Text string }](r)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Text) == "" {
			return nil, invalid{errors.New("feedback is required")}
		}
		rows, err := e.Store.QueryRun().Where(orm.Eq("ID", int(id))).All(ctx)
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, errors.New("unknown job")
		}
		j := rows[0]
		var label string
		switch r.PathValue("action") {
		case "answer":
			if j.Status != engine.Waiting {
				return nil, errors.New("ticket is not waiting for input")
			}
			label = issues.Continue
		case "changes":
			if j.Status != engine.Ready && j.Status != engine.Blocked {
				return nil, errors.New("MR is not ready for review")
			}
			label = issues.Changes
		default:
			return nil, invalid{errors.New("unknown action")}
		}
		pid, iid := int64(j.ProjectID), int64(j.IssueID)
		if _, err = e.Project(pid); err != nil {
			return nil, err
		}
		if label == issues.Changes {
			if j.MergeRequest > 0 {
				m, x := e.Forge.GetMR(ctx, pid, int64(j.MergeRequest))
				if x != nil {
					return nil, x
				}
				if m.State != "opened" {
					return nil, errors.New("merge request is no longer open")
				}
			}
			issue, x := e.Forge.Ticket(ctx, pid, iid)
			if x != nil {
				return nil, x
			}
			if issue.State == "closed" {
				if x = e.Forge.ReopenTicket(ctx, pid, iid); x != nil {
					return nil, x
				}
			}
		}
		if _, err = e.Forge.Comment(ctx, pid, iid, in.Text); err != nil {
			return nil, err
		}
		if err = e.Forge.Labels(ctx, pid, iid, label, nil); err != nil {
			return nil, fmt.Errorf("feedback saved; apply %s to deliver it: %w", label, err)
		}
		e.Wake()
		return nil, nil
	})
	expected := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(raw))
		if token == "" || !ok || subtle.ConstantTimeCompare(got[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "operator authentication required", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
