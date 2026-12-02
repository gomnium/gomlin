package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestSplashWaitsForOverviewAndFirstDisplay(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.receive(result{kind: "overview", value: protocol.Overview{}})
	if m.page != "splash" {
		t.Fatal("fast API skipped the splash")
	}
	m.Update(splashElapsed{})
	if m.page != "" {
		t.Fatal("ready dashboard did not open")
	}
	m = New(t.Context(), nil, DefaultTheme())
	m.Update(splashElapsed{})
	m.receive(result{kind: "overview", err: errors.New("offline")})
	if m.page != "splash" || !strings.Contains(m.View().Content, "offline") {
		t.Fatal("failed startup left the splash")
	}
	m.receive(result{kind: "overview", value: protocol.Overview{}})
	if m.page != "" {
		t.Fatal("slow startup did not finish")
	}
}

func TestSplashClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(t.Context(), nil, DefaultTheme())
		version := buildinfo.Current().Label()
		badgeWidth := lg.Width(version) + 2
		firstFit := 2*badgeWidth + 4
		for _, size := range []struct {
			width, height int
			badge         bool
		}{
			{80, 24, true},
			{firstFit, 10, true},
			{firstFit - 1, 10, false},
			{6, 3, false},
			{5, 1, false},
		} {
			m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
			rows := strings.Split(ansi.Strip(m.View().Content), "\n")
			clock := time.Now().Format("15:04")
			left := (size.width - len(clock)) / 2
			want := strings.Repeat(" ", left) + clock
			if size.badge {
				want += strings.Repeat(" ", size.width-lg.Width(want)-badgeWidth+1) + version
			}
			if len(rows) != size.height || strings.TrimRight(rows[len(rows)-1], " ") != want {
				t.Errorf("%dx%d splash ends with %q across %d rows, want %q across %d rows", size.width, size.height, rows[len(rows)-1], len(rows), want, size.height)
			}
		}

		m.Update(tea.WindowSizeMsg{Width: 80, Height: 3})
		m.receive(result{kind: "connect", err: errors.New("offline")})
		before := time.Now().Format("15:04")
		_, nextFrame := m.Update(m.spin.Tick())
		time.Sleep(time.Minute)
		m.Update(nextFrame())
		after := time.Now().Format("15:04")
		view := ansi.Strip(m.View().Content)
		rows := strings.Split(view, "\n")
		if before == after || len(rows) != 3 ||
			!strings.Contains(strings.Join(rows[:2], "\n"), "offline · r retry · q close") ||
			strings.Index(rows[2], after) != (80-len(after))/2 {
			t.Fatalf("failed splash did not refresh from %s to %s with retry and quit visible:\n%s", before, after, view)
		}
	})
}

func TestDashboardOpensOverviewWithLegacyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, []byte(`{"layout":"classic"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadClientConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), nil, cfg.Theme)
	defer m.Close()
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
	m.Update(result{kind: "overview", value: protocol.Overview{}})
	m.Update(splashElapsed{})

	view := ansi.Strip(m.View().Content)
	for _, label := range []string{"API online", "1 Overview", "No active tickets."} {
		if !strings.Contains(view, label) {
			t.Fatalf("overview missing %q:\n%s", label, view)
		}
	}
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "No live ticket sessions reported.") {
		t.Fatalf("Live jobs tab did not open:\n%s", view)
	}
}

func TestSplashArtworkFitsTerminal(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		mark string
	}{
		{120, 36, strings.Split(largeDeveloper, "\n")[7]},
		{80, 24, strings.Split(developerMark, "\n")[7]},
		{22, 16, strings.Split(compactMark, "\n")[3]},
		{32, 9, strings.Split(wordmark, "\n")[0]},
		{12, 6, "Gomlin"},
	} {
		logo := ansi.Strip(DefaultTheme().splashLogo(tc.w, tc.h-4))
		if !strings.Contains(logo, strings.TrimSpace(tc.mark)) || lg.Width(logo) > tc.w || lg.Height(logo) > tc.h-4 {
			t.Fatalf("%dx%d wrong logo:\n%s", tc.w, tc.h, logo)
		}
	}
}

func TestTitledDialogSharesFrameWithFooter(t *testing.T) {
	for _, title := range []string{"Help · Jobs", "Draft #72 · gomnium/gomlin", strings.Repeat("広", 80)} {
		for _, width := range []int{3, 8, 32, 61, 86} {
			for _, warn := range []bool{false, true} {
				panel := strings.Split(ansi.Strip(DefaultTheme().dialog(title, "Content", "● ACP connected", "? Help", width, 10, warn)), "\n")
				if len(panel) != 10 {
					t.Fatalf("height %d", len(panel))
				}
				for _, line := range panel {
					if lg.Width(line) != width {
						t.Fatalf("width %d: %q", width, line)
					}
				}
				if !strings.HasPrefix(panel[0], "╭") || !strings.HasSuffix(panel[0], "╮") {
					t.Fatalf("open frame: %q", panel)
				}
				for _, row := range panel[1:9] {
					if !strings.HasPrefix(row, "│") || !strings.HasSuffix(row, "│") {
						t.Fatalf("broken edge: %q", row)
					}
				}
				if !strings.HasPrefix(panel[9], "▐") || !strings.HasSuffix(panel[9], "▌") {
					t.Fatalf("footer must close the frame: %q", panel[9])
				}
				if width >= 32 {
					if !strings.Contains(panel[0], fit(title, 6)) || !strings.Contains(panel[9], "? Help") {
						t.Fatalf("missing title or help: %q", panel)
					}
				}
			}
		}
	}
}

func TestReopenedDraftAndScrollablePlannerQuestion(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
	draft := "First editable line\n" + strings.Repeat("Existing acceptance criterion\n", 30) + "Last line"
	s := protocol.Conversation{ID: "draft-session", Draft: 71, Input: draft, Connected: true}
	m.receive(result{kind: "opened", value: s})
	if m.input.Value() != draft || m.input.Line() != 0 {
		t.Fatal("draft must open intact at the first line")
	}
	source := "## Design\n\n1. **Question:** Which mascot?\n\n`Cmd`"
	m.input.SetValue(source)
	m.key(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	w0, h0 := m.dimensions()
	_, body, _, _ := m.panel(w0, h0)
	if m.page != "draft-read" || strings.Contains(ansi.Strip(body), "**") || !strings.Contains(ansi.Strip(body), "Question:") {
		t.Fatalf("draft reader: %s", body)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.page != "edit" || m.input.Value() != source {
		t.Fatal("reader changed the draft source")
	}
	m.input.SetValue("")
	s.Messages = []protocol.Message{{Role: "You", Text: draft}, {Role: "Planner", Text: "**Which behavior should take priority?**\n" + strings.Repeat("Supporting detail\n", 25) + "Last question?"}}
	m.receive(result{kind: "session", value: s})
	w, h := m.dimensions()
	check := func(want string) {
		t.Helper()
		_, b, _, _ := m.panel(w, h)
		if !strings.Contains(ansi.Strip(b), want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	check("Which behavior should take priority?")
	_, body, _, _ = m.panel(w, h)
	if strings.Contains(ansi.Strip(body), "**") {
		t.Fatal("planner reply contains raw emphasis")
	}
	check("Your reply")
	check("Reply to the planner")
	if m.input.Height() > 3 {
		t.Fatal("empty reply occupied the conversation")
	}
	for range 10 {
		m.key(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	check("Last question?")
	for range 15 {
		m.key(tea.KeyPressMsg{Code: tea.KeyPgUp})
	}
	check("First editable line")
	m.input.SetValue(draft)
	if m.input.Value() != draft || m.input.Height() <= 3 {
		t.Fatal("long reply was cut off or did not expand")
	}
}

func TestPlannerSendWaitsForActualResponse(t *testing.T) {
	for _, followup := range []bool{false, true} {
		m := New(t.Context(), nil, DefaultTheme())
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
		s := protocol.Conversation{ID: "draft", Draft: 72, Input: "The saved description", Connected: true}
		m.receive(result{kind: "opened", value: s})
		if followup {
			s.Messages = []protocol.Message{{Role: "You", Text: s.Input}, {Role: "Planner", Text: "Which width?"}}
			m.receive(result{kind: "session", value: s})
			m.input.SetValue("Use 80 columns.")
		}
		text := m.input.Value()
		oldGen := m.gen
		if cmd := m.send(); cmd == nil {
			t.Fatal("send was ignored")
		}
		checkWaiting := func(want string) {
			t.Helper()
			w, h := m.dimensions()
			_, body, footer, _ := m.panel(w, h)
			if !strings.Contains(ansi.Strip(body), want) || strings.Contains(body, "Your reply") || strings.Contains(body, "Reply to the planner") || strings.Contains(footer, " send") {
				t.Fatalf("waiting UI: %q / %q", body, footer)
			}
			before := m.input.Value()
			m.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
			m.Update(tea.PasteMsg{Content: "hidden paste"})
			if before != m.input.Value() || m.send() != nil {
				t.Fatal("hidden editor took input")
			}
		}
		checkWaiting("Sending to planner")
		m.receive(result{kind: "session", gen: oldGen, value: s})
		checkWaiting("Sending to planner")
		m.receive(result{kind: "sent", gen: m.gen})
		checkWaiting("Waiting for planner")
		s.Messages = append(s.Messages, protocol.Message{Role: "You", Text: text})
		s.Busy = true
		s.Activity = "Receiving planner reply"
		m.receive(result{kind: "session", gen: m.gen, value: s})
		checkWaiting("Receiving planner reply")
		m.key(tea.KeyPressMsg{Code: '?', Text: "?"})
		if !m.helpOpen || !strings.Contains(ansi.Strip(m.helpView()), "Help · Waiting for planner") {
			t.Fatal("wrong waiting Help")
		}
		s.Busy = false
		s.Messages = append(s.Messages, protocol.Message{Role: "Planner", Text: "Which footer should change?"})
		m.receive(result{kind: "session", gen: m.gen, value: s})
		m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
		w, h := m.dimensions()
		_, body, footer, _ := m.panel(w, h)
		if m.helpOpen || !strings.Contains(ansi.Strip(body), "Which footer should change?") || !strings.Contains(body, "Your reply") || !strings.Contains(footer, " send") {
			t.Fatal(body, footer)
		}
	}
}

func TestFailedPlannerTurnKeepsEditorUsable(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	s := protocol.Conversation{ID: "draft", Draft: 72, Input: "Keep this request", Connected: true}
	m.receive(result{kind: "opened", value: s})
	m.send()
	m.receive(result{kind: "sent", gen: m.gen, err: errors.New("send failed")})
	if m.plannerWaiting() || m.working || m.input.Value() != s.Input || !strings.Contains(ansi.Strip(m.View().Content), "send failed") {
		t.Fatal("send error lost")
	}
	m.send()
	m.receive(result{kind: "sent", gen: m.gen})
	s.Messages = []protocol.Message{{Role: "You", Text: s.Input}}
	s.Error = "adapter timed out"
	m.receive(result{kind: "session", gen: m.gen, value: s})
	w, h := m.dimensions()
	_, body, footer, warn := m.panel(w, h)
	if !warn || !strings.Contains(footer, s.Error) || !strings.Contains(body, "Follow up") || strings.Contains(body, "Your reply") {
		t.Fatal(body, footer)
	}
}

func TestContextHelpPreservesDraftAndFilter(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 86, Height: 24})
	m.page = ""
	m.tab = 2
	question := tea.KeyPressMsg{Code: '?', Text: "?"}
	m.key(question)
	if !strings.Contains(ansi.Strip(m.View().Content), "Help · History") {
		t.Fatal("wrong dashboard context")
	}
	m.key(question)
	m.page = "projects"
	m.key(question)
	if !strings.Contains(ansi.Strip(m.View().Content), "Help · Choose a project") {
		t.Fatal("wrong picker context")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.picker.SetItems([]list.Item{item{1, "Gomlin", ""}})
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.key(question)
	if m.helpOpen || m.picker.FilterInput.Value() != "?" {
		t.Fatal("question mark did not reach filter")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyF1})
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.picker.FilterInput.Value() != "?" || m.picker.FilterState() != list.Filtering {
		t.Fatal("Help changed filter")
	}
	m.receive(result{kind: "opened", value: protocol.Conversation{ID: "test", Draft: 72, Input: "Prefilled", Connected: true}})
	m.key(question)
	if !m.helpOpen || !strings.Contains(m.helpView(), "Help · Reopened draft") {
		t.Fatal("missing reopened draft context")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.input.MoveToEnd()
	m.key(question)
	if m.helpOpen || m.input.Value() != "Prefilled?" {
		t.Fatal("punctuation lost")
	}
	cursor := m.input.Column()
	m.key(tea.KeyPressMsg{Code: tea.KeyF1})
	m.Update(tea.PasteMsg{Content: "filtered"})
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.helpOpen || m.input.Value() != "Prefilled?" || m.input.Column() != cursor || m.page != "edit" {
		t.Fatal("Help changed the editor")
	}
}

func TestDetailsOffersReviewRetry(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.openDetails(protocol.Job{ID: 85, Status: "blocked", Detail: "Invalid corrected review: unknown criterion"})
	_, _, footer, _ := m.panel(90, 30)
	if strings.Contains(footer, "Retry review") {
		t.Fatal(footer)
	}
	m.job.CanRetryReview = true
	_, body, footer, _ := m.panel(90, 30)
	if !strings.Contains(body, m.job.Detail) || !strings.Contains(footer, "Retry review") {
		t.Fatalf("missing retry action or reason: %s / %s", body, footer)
	}
}

func TestDetailsFollowTicketAcrossRefreshAndShowRepairBudget(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	limit := 2
	j := protocol.Job{ID: 74, Issue: 74, ProjectName: "gomnium/gomlin", Status: "running", Stage: "dev", RepairLimit: &limit, Live: &protocol.LiveTurn{Role: "dev", Activity: "Read files · internal/tui/view.go"}}
	other := protocol.Job{ID: 9, Status: "blocked"}
	m.page, m.job = "details", j
	m.receive(result{kind: "overview", value: protocol.Overview{Jobs: []protocol.Job{other, j}}})
	title, body, _, _ := m.panel(90, 30)
	if !strings.Contains(title, j.ProjectName) || !strings.Contains(body, "Read files") || !strings.Contains(body, "0 of 2 repairs used") {
		t.Fatal(body)
	}
	m.tab = 1
	if jobs := m.jobs(); len(jobs) != 1 || jobs[0].ID != j.ID {
		t.Fatalf("live jobs: %+v", jobs)
	}
	j.Status, j.Live, j.Detail = "blocked", nil, "permission required"
	m.receive(result{kind: "overview", value: protocol.Overview{Jobs: []protocol.Job{other, j}}})
	_, body, footer, _ := m.panel(90, 30)
	if len(m.jobs()) != 0 || !strings.Contains(body, j.Detail) || strings.Contains(body, "Read files") || !strings.Contains(footer, "Request changes") {
		t.Fatalf("stale details: %s / %s", body, footer)
	}
}
