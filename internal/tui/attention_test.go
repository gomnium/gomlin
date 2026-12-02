package tui

import (
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestAttentionAnswerCanBeRetriedAndRestoresUnsentPlannerText(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/jobs/9/answer" {
			t.Errorf("answer request %s %s", r.Method, r.URL.Path)
		}
		var body struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Text != "Use the project settings." {
			t.Errorf("answer %q: %v", body.Text, err)
		}
		if calls.Add(1) == 1 {
			http.Error(w, `{"error":"try again"}`, http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), c, DefaultTheme())
	m.page = "edit"
	m.session = protocol.Conversation{ID: "original", Connected: true}
	m.input.SetValue("Unsent ticket description")
	m.status.Jobs = []protocol.Job{{ID: 7, Status: "running"}, {ID: 8, Status: "blocked"}, {ID: 9, Status: "needs input", Detail: "Which settings?"}}
	m.key(tea.KeyPressMsg{Code: tea.KeyF2})
	if m.page != "attention" || len(m.picker.Items()) != 2 {
		t.Fatal("attention should list both actionable tickets")
	}
	m.picker.Select(1)
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.page != "answer" || m.job.ID != 9 || m.input.Value() != "" {
		t.Fatal("wrong question or leaked editor contents")
	}
	send := tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	if cmd := m.key(send); cmd != nil {
		t.Fatal("sent blank reply")
	}
	m.input.SetValue("Use the project settings.")
	for range 2 {
		cmd := m.key(send)
		if cmd == nil || m.key(send) != nil {
			t.Fatal("expected exactly one submission per attempt")
		}
		m.receive(cmd().(result))
		if calls.Load() == 1 && (m.page != "answer" || m.err == "" || m.input.Value() != "Use the project settings.") {
			t.Fatal("lost reply or hid error")
		}
	}
	if calls.Load() != 2 || m.page != "edit" || m.saved != nil || m.input.Value() != "Unsent ticket description" || m.session.ID != "original" {
		t.Fatal("did not return to original planner session and text")
	}
}

func TestProviderTerminalTicketsMoveToHistoryAndLeaveAttention(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	jobs := []protocol.Job{
		{ID: 1, ProjectName: "gomnium/gomlin", Issue: 74, Status: "blocked"},
		{ID: 2, ProjectName: "gomnium/gomlin", Issue: 75, Status: "needs input"},
		{ID: 3, ProjectName: "gomnium/gomlin", Issue: 76, Status: "ready to merge"},
	}
	m.w, m.h = 80, 24
	m.status.Jobs = jobs
	m.attention()
	if m.page != "attention" || len(m.picker.Items()) != 2 {
		t.Fatal("expected both tickets in the attention picker")
	}
	jobs = append([]protocol.Job(nil), jobs...)
	jobs[0].Status = protocol.IssueUnavailable
	jobs[1].Status = "closed"
	jobs[2].Status = "merge request unavailable"
	m.receive(result{kind: "overview", value: protocol.Overview{Jobs: jobs}})
	if len(m.picker.Items()) != 0 || len(m.attentionItems()) != 0 {
		t.Fatal("terminal tickets still need attention")
	}
	if rows := m.jobs(); len(rows) != 1 || rows[0].ID != 3 {
		t.Fatalf("Overview = %+v", rows)
	}
	overview, _ := m.dashboard()
	if !strings.Contains(ansi.Strip(overview), "MR unavailable") {
		t.Fatalf("missing MR status in Overview: %s", overview)
	}
	m.tab = 2
	if rows := m.jobs(); len(rows) != 2 || rows[0].Status != protocol.IssueUnavailable || rows[1].Status != "closed" {
		t.Fatalf("History = %+v", rows)
	}
	history, _ := m.dashboard()
	if !strings.Contains(ansi.Strip(history), "Issue unavailable") {
		t.Fatalf("missing unavailable issue status in History: %s", history)
	}
}

func TestDashboardAttentionFooterColors(t *testing.T) {
	th := DefaultTheme()
	th.warning = lg.Color("#DD8844")
	th.footerBackground = lg.Color("#334455")
	m := New(t.Context(), nil, th)
	m.page, m.w, m.h = "", 100, 28
	m.status.Workers = 2

	check := func(prefix string, band, count color.Color, countWidth int) {
		t.Helper()
		view := m.View().Content
		lines := strings.Split(ansi.Strip(view), "\n")
		if got := lines[m.h-1]; !strings.HasPrefix(got, prefix) {
			t.Fatalf("footer = %q, want prefix %q", got, prefix)
		}
		canvas := lg.NewCanvas(m.w, m.h).Compose(lg.NewLayer(view))
		for x := range m.w {
			want := band
			if x < countWidth {
				want = count
			}
			bg := canvas.CellAt(x, m.h-1).Style.Bg
			if bg == nil || color.NRGBAModel.Convert(bg) != color.NRGBAModel.Convert(want) {
				t.Fatalf("footer background at column %d = %v, want %v", x, bg, want)
			}
		}
	}

	check(" C Create · ? Help · q Quit", th.footerBackground, nil, 0)
	m.status.Jobs = []protocol.Job{{ID: 1, Status: "blocked"}}
	check(" 1 need attention · E Open · 2 workers", th.footerBackground, th.warning, len(" 1 need attention"))
	m.w = 20
	check(" 1 need attention", th.footerBackground, th.warning, len(" 1 need attention"))
	m.w = 100
	m.status.Error = "Server error"
	check(" Server error", th.warning, nil, 0)
	m.overviewErr = "Overview error"
	check(" Overview error", th.warning, nil, 0)
	m.err = "Dashboard error"
	check(" Dashboard error", th.warning, nil, 0)

	m.status.Jobs = append(m.status.Jobs, protocol.Job{ID: 2, Status: "needs input"})
	m.key(tea.KeyPressMsg{Code: 'E', Text: "E"})
	if m.page != "attention" || len(m.picker.Items()) != 2 {
		t.Fatal("dashboard shortcut did not open the attention picker")
	}
}

func TestPlannerFooterWithAttentionPending(t *testing.T) {
	for _, dialogError := range []string{"", "Planner request failed"} {
		t.Run("error="+dialogError, func(t *testing.T) {
			th := DefaultTheme()
			m := New(t.Context(), nil, th)
			m.page, m.w, m.h = "edit", 100, 28
			m.session.Connected = true
			m.err = dialogError
			w, h := m.dimensions()
			left, bottom := (m.w-w)/2, (m.h-h)/2+h-1
			baseline := lg.NewCanvas(m.w, m.h).Compose(lg.NewLayer(m.View().Content))
			m.receive(result{kind: "overview", value: protocol.Overview{
				Jobs: []protocol.Job{{ID: 1, Status: "blocked"}},
			}})
			view := m.View().Content
			canvas := lg.NewCanvas(m.w, m.h).Compose(lg.NewLayer(view))
			for y := bottom - 1; y <= bottom; y++ {
				for x := left; x < left+w; x++ {
					got, want := canvas.CellAt(x, y), baseline.CellAt(x, y)
					if *got != *want {
						t.Fatalf("planner footer cell (%d,%d) changed from %+v to %+v", x, y, want, got)
					}
				}
			}

			lines := strings.Split(ansi.Strip(view), "\n")
			if !strings.Contains(lines[m.h-1], "1 need attention") {
				t.Fatal("attention count missing from dashboard behind planner")
			}
			shade := canvas.CellAt(len(" 1 need attention"), m.h-1).Style
			if shade.Fg == nil || shade.Bg == nil ||
				color.NRGBAModel.Convert(shade.Fg) != color.NRGBAModel.Convert(th.backdrop) ||
				color.NRGBAModel.Convert(shade.Bg) != color.NRGBAModel.Convert(th.background) {
				t.Fatalf("dashboard footer behind planner was not dimmed: %+v", shade)
			}
		})
	}
}

func TestDashboardAttentionUpdatesBehindDialog(t *testing.T) {
	th := DefaultTheme()
	th.warning = lg.Color("#DD8844")
	m := New(t.Context(), nil, th)
	m.page, m.w, m.h = "", 100, 28
	jobs := []protocol.Job{{ID: 1, Status: "blocked"}, {ID: 2, Status: "needs input"}}
	update := func(jobs []protocol.Job, overviewError string) {
		m.receive(result{kind: "overview", value: protocol.Overview{Jobs: jobs, Error: overviewError}})
	}
	check := func(prefix string, highlightWidth int, dialogOpen bool) {
		t.Helper()
		view := m.View().Content
		lines := strings.Split(ansi.Strip(view), "\n")
		if got := lines[m.h-1]; !strings.HasPrefix(got, prefix) {
			t.Fatalf("footer = %q, want prefix %q", got, prefix)
		}
		canvas := lg.NewCanvas(m.w, m.h).Compose(lg.NewLayer(view))
		for x := range m.w {
			want := th.footerBackground
			if dialogOpen {
				want = th.background
			}
			if x < highlightWidth {
				want = th.warning
			}
			cell := canvas.CellAt(x, m.h-1)
			if cell.Style.Bg == nil || color.NRGBAModel.Convert(cell.Style.Bg) != color.NRGBAModel.Convert(want) {
				t.Fatalf("footer column %d background = %v, want %v", x, cell.Style.Bg, want)
			}
			if x < highlightWidth && (cell.Style.Fg == nil ||
				color.NRGBAModel.Convert(cell.Style.Fg) != color.NRGBAModel.Convert(th.footerText)) {
				t.Fatalf("footer column %d foreground = %v, want %v", x, cell.Style.Fg, th.footerText)
			}
		}
		if dialogOpen {
			_, h := m.dimensions()
			dialogFooter := lines[(m.h-h)/2+h-1]
			if !strings.Contains(dialogFooter, "Enter open · Esc close") {
				t.Fatalf("dialog footer = %q", dialogFooter)
			}
		}
	}

	const two = " 2 need attention"
	const one = " 1 need attention"
	const shortcuts = " · E Open"
	update(jobs, "")
	check(two+shortcuts, len(two), false)
	m.key(tea.KeyPressMsg{Code: 'E', Text: "E"})
	check(two+shortcuts, len(two), true)
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	check(two+shortcuts, len(two), false)
	m.key(tea.KeyPressMsg{Code: 'E', Text: "E"})
	update(jobs[:1], "")
	check(one+shortcuts, len(one), true)
	update(jobs[:1], "Server error")
	check(" Server error", 0, true)
	update(nil, "")
	check(" C Create · ? Help · q Quit", 0, true)
}
