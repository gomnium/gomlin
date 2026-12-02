package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestDraftNavigationAndConfirmedClosure(t *testing.T) {
	var draftsClosed, sessionsClosed atomic.Int32
	var refuse atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":45,"name":"gomnium/gomlin"},{"id":46,"name":"gomnium/gomnium"}]`)
	})
	mux.HandleFunc("GET /v1/projects/{pid}/drafts", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("pid") == "45" && draftsClosed.Load() == 0 {
			fmt.Fprint(w, `[{"id":72,"title":"My saved draft"}]`)
		} else {
			fmt.Fprint(w, "[]")
		}
	})
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Project, Draft int64 }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(protocol.Conversation{Project: req.Project, Draft: req.Draft, ID: "sample", Connected: true, Input: "Saved description"})
	})
	mux.HandleFunc("DELETE /v1/sessions/sample", func(w http.ResponseWriter, _ *http.Request) { sessionsClosed.Add(1) })
	mux.HandleFunc("POST /v1/projects/45/drafts/72/close", func(w http.ResponseWriter, _ *http.Request) {
		if refuse.Load() {
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":"no longer an open draft"}`)
			return
		}
		draftsClosed.Add(1)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := client.New(srv.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), c, DefaultTheme())
	m.page = ""
	var apply func(tea.Cmd)
	apply = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch x := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range x {
				apply(c)
			}
		case result:
			next := m.receive(x)
			if x.kind != "opened" {
				apply(next)
			}
		}
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	f4 := tea.KeyPressMsg{Code: tea.KeyF4}
	yes := tea.KeyPressMsg{Code: 'y', Text: "y"}
	key := func(k tea.KeyPressMsg) { apply(m.key(k)) }
	selected := func() item { return m.picker.SelectedItem().(item) }
	apply(m.openProjects())
	m.picker.Select(1)
	key(enter)
	key(esc)
	if m.page != "projects" || selected().id != 46 {
		t.Fatal("back did not restore selected project")
	}
	m.picker.Select(0)
	key(enter)
	key(f4)
	if m.confirm != nil {
		t.Fatal("offered to close New ticket")
	}
	m.picker.Select(1)
	key(enter)
	key(esc)
	if m.page != "drafts" || selected().id != 72 || sessionsClosed.Load() != 1 {
		t.Fatal("back did not release planner and restore draft picker")
	}
	key(enter)
	key(f4)
	if m.confirm == nil || !strings.Contains(m.confirmationView(), "gomnium/gomlin #72") || !strings.Contains(m.confirmationView(), "My saved draft") {
		t.Fatal("missing close target")
	}
	key(enter)
	if draftsClosed.Load() != 0 || m.page != "edit" || m.confirm != nil || m.input.Value() != "Saved description" {
		t.Fatal("cancel changed draft")
	}
	m.input.SetValue("Unsaved edit")
	key(esc)
	key(esc)
	if m.page != "edit" || m.input.Value() != "Unsaved edit" {
		t.Fatal("cancel lost edit")
	}
	key(esc)
	key(yes)
	if m.page != "drafts" || draftsClosed.Load() != 0 {
		t.Fatal("going back closed issue")
	}
	key(f4)
	refuse.Store(true)
	key(yes)
	if m.confirm == nil || !strings.Contains(m.confirmationView(), "no longer an open draft") {
		t.Fatal("close failure hidden")
	}
	key(esc)
	key(enter)
	key(f4)
	refuse.Store(false)
	key(yes)
	if m.confirm != nil || draftsClosed.Load() != 1 || sessionsClosed.Load() != 3 || m.page != "drafts" || selected().id != 0 || len(m.picker.Items()) != 1 {
		t.Fatal("closing draft did not return to New ticket and refresh list")
	}
}
