package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/activity"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestAgentSelectionFreezeAndHistory(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.ready = true
	j := protocol.Job{ID: 7, Issue: 74, Stage: "developer", Status: "running", Live: &protocol.LiveTurn{Role: "developer", StartedAt: 100}}
	m.openDetails(j)
	data := activity.Snapshot{Agents: []activity.Agent{
		{ID: "root", Title: "Developer", State: "running", Message: "parent message"},
		{ID: "test", Parent: "root", Title: "Check TUI tests", State: "running", Message: "child message", Tools: []activity.Tool{{Title: "go test", Output: strings.Repeat("line\n", 40) + "latest line"}}},
	}}
	result := activityResult{job: j.ID, generation: m.watch.generation, started: 100, data: data}
	var feed activity.Feed
	feed.Start("root")
	feed.Child("test", "root", []byte(`{"title":"Check TUI tests"}`), time.Time{})
	feed.Observe("root", "", "usage_update", []byte(`{"used":82700,"size":475000}`), time.Time{})
	feed.Observe("test", "root", "usage_update", []byte(`{"used":150000,"size":475000}`), time.Time{})
	// Check the first selection with the feed's actual ACP-derived snapshot.
	snapshot := feed.Snapshot()
	snapshot.ContextWarningTokens = 140000
	m.updateActivity(activityResult{job: j.ID, generation: m.watch.generation, started: 100, data: snapshot})
	_, rootBody, _ := m.watchPanel(90, 28)
	if !strings.Contains(rootBody, "17% · 82.7K / 475K · Smart zone") {
		t.Fatal(rootBody)
	}
	m.watchKey("down")
	_, childBody, _ := m.watchPanel(90, 28)
	if !strings.Contains(childBody, "32% · 150K / 475K · Over threshold") {
		t.Fatal(childBody)
	}
	m.watchKey("up")
	var omitted activity.Snapshot
	if err := json.Unmarshal([]byte(`{"agents":[{"id":"root","context":{"used":82700,"size":475000}}]}`), &omitted); err != nil {
		t.Fatal(err)
	}
	m.updateActivity(activityResult{job: j.ID, generation: m.watch.generation, started: 100, data: omitted})
	_, neutralBody, _ := m.watchPanel(90, 28)
	if !strings.HasSuffix(ansi.Strip(neutralBody), "17% · 82.7K / 475K") {
		t.Fatal(neutralBody)
	}
	m.updateActivity(result)
	m.watchKey("down")
	_, body, _, _ := m.panel(90, 28)
	if !strings.Contains(body, "Check TUI tests") || !strings.Contains(body, "latest line") || strings.Contains(body, "parent message") {
		t.Fatal(body)
	}
	m.watchKey("enter")
	m.watchKey("pgup")
	before := m.watch.frozen
	data.Agents[1].Tools[0].Output = "fresh output"
	m.updateActivity(result)
	if before == "" || m.watch.frozen != before || strings.Contains(before, "fresh output") {
		t.Fatal("scroll moved")
	}
	m.watchKey("F")
	_, body, _, _ = m.panel(70, 20)
	if !strings.Contains(body, "fresh output") {
		t.Fatal(body)
	}
	m.watchKey("esc")
	_, body, _, _ = m.panel(40, 16)
	if !strings.Contains(ansi.Strip(body), "1/1 sub") {
		t.Fatal(body)
	}
	m.watchKey("right")
	_, body, _, _ = m.panel(90, 30)
	if !strings.Contains(body, "No saved sessions") {
		t.Fatal(body)
	}
	m.openDetails(protocol.Job{ID: 8})
	m.updateActivity(result)
	if len(m.watch.snapshot.Agents) != 0 {
		t.Fatal("accepted previous ticket's output")
	}
}

func TestLiveSidebarStaysInPlace(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.ready = true
	m.job = protocol.Job{ID: 74, Live: &protocol.LiveTurn{Role: "developer"}}
	root := activity.Agent{ID: "root-0001234567", Title: "developer", State: "running"}
	rows := []activity.Agent{root}
	column := -1
	for _, state := range []string{"", "running", "finished"} {
		expected := "0/0"
		if state != "" {
			rows = []activity.Agent{root, {ID: "child-1119999999", Title: "Review", Parent: root.ID, State: state}}
			if state == "running" {
				expected = "1/1"
			} else {
				expected = "0/1"
			}
		}
		m.watch.snapshot.Agents = rows
		_, body, _ := m.watchPanel(96, 24)
		plain := ansi.Strip(body)
		if !strings.Contains(plain, expected+" subagents running") || !strings.Contains(plain, "Session #1") || !strings.Contains(plain, "…1234567") {
			t.Fatal(plain)
		}
		for _, line := range strings.Split(plain, "\n") {
			if before, _, found := strings.Cut(line, "│"); found {
				x := ansi.StringWidth(before)
				if column >= 0 && x != column {
					t.Fatalf("divider moved %d -> %d\n%s", column, x, line)
				}
				column = x
			}
		}
	}
	if column <= 0 {
		t.Fatal("missing sidebar")
	}
}

func TestLiveContextGaugeZones(t *testing.T) {
	theme := DefaultTheme()
	for _, tc := range []struct {
		name      string
		reading   *activity.Context
		threshold int
		label     string
		color     string
	}{
		{"below 80%", &activity.Context{Used: 111999, Size: 475000}, 140000, "24% · 112K / 475K · Smart zone", "38;2;0;128;0"},
		{"at 80%", &activity.Context{Used: 112000, Size: 475000}, 140000, "24% · 112K / 475K · Near threshold", "38;2;255;180;84"},
		{"above 80%", &activity.Context{Used: 112001, Size: 475000}, 140000, "24% · 112K / 475K · Near threshold", "38;2;255;180;84"},
		{"below threshold", &activity.Context{Used: 139999, Size: 475000}, 140000, "29% · 140K / 475K · Near threshold", "38;2;255;180;84"},
		{"at threshold", &activity.Context{Used: 140000, Size: 475000}, 140000, "29% · 140K / 475K · Near threshold", "38;2;255;180;84"},
		{"above threshold", &activity.Context{Used: 140001, Size: 475000}, 140000, "29% · 140K / 475K · Over threshold", "38;2;255;128;123"},
		{"over threshold", &activity.Context{Used: 150000, Size: 475000}, 140000, "32% · 150K / 475K · Over threshold", "38;2;255;128;123"},
		{"fractional boundary", &activity.Context{Used: 112000, Size: 475000}, 140001, "24% · 112K / 475K · Smart zone", "38;2;0;128;0"},
		{"zero threshold", &activity.Context{Used: 82700, Size: 475000}, 0, "17% · 82.7K / 475K", "38;2;216;220;223"},
		{"half percentage rounds up", &activity.Context{Used: 29000, Size: 200000}, 0, "15% · 29K / 200K", "38;2;216;220;223"},
		{"missing", nil, 140000, "Context unavailable", ""},
		{"negative usage", &activity.Context{Used: -1, Size: 475000}, 140000, "Context unavailable", ""},
		{"invalid window", &activity.Context{Used: 1}, 140000, "Context unavailable", ""},
		{"measured zero", &activity.Context{Size: 475000}, 140000, "0% · 0 / 475K · Smart zone", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := theme.liveContextGauge(tc.reading, tc.threshold, 100)
			plain := ansi.Strip(got)
			if !strings.HasSuffix(plain, tc.label) || tc.color != "" && !strings.Contains(got, tc.color) {
				t.Fatalf("gauge = %q", got)
			}
		})
	}
}

func TestLiveContextGaugeScreenshotFixture(t *testing.T) {
	bar := strings.Repeat("━", 24)
	for _, tc := range []struct {
		name  string
		width int
		lines []string
	}{
		{"wide", 100, []string{"Context " + bar + " 12% · 31.3K / 258.4K · Smart zone"}},
		{"narrow", 25, []string{"Context", strings.Repeat("━", 19), "12%", "31.3K / 258.4K", "Smart zone"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(t.Context(), nil, DefaultTheme())
			m.ready = true
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 18})
			m.openDetails(protocol.Job{Issue: 86, Status: "running", MR: 91, MRURL: "https://example.test/merge_requests/91",
				Rounds: 1, RepairLimit: new(2), Live: &protocol.LiveTurn{Role: "developer"},
			})
			m.watch.snapshot = activity.Snapshot{ContextWarningTokens: 140000, Agents: []activity.Agent{
				{ID: "root", Title: "Developer", Context: &activity.Context{Used: 31300, Size: 258400}},
			}}
			screen := m.View().Content
			var lines []string
			for _, line := range strings.Split(ansi.Strip(screen), "\n") {
				if _, content, ok := strings.Cut(line, "│ "); ok {
					if content, ok := strings.CutSuffix(strings.TrimRight(content, " "), "│"); ok {
						lines = append(lines, strings.TrimSpace(content))
					}
				}
			}
			got := strings.Join(lines, "\n")
			if !strings.HasSuffix(got, strings.Join(tc.lines, "\n")) {
				t.Fatal(ansi.Strip(screen))
			}
		})
	}
}

func TestLiveContextGaugeSolidColors(t *testing.T) {
	theme := DefaultTheme()
	got := theme.liveContextGauge(&activity.Context{Used: 150000, Size: 475000}, 140000, 100)
	want := "Context \x1b[38;2;255;128;123m" + strings.Repeat("━", 8) + "\x1b[m" +
		"\x1b[38;2;96;105;112m" + strings.Repeat("━", 16) + "\x1b[m" +
		" 32% · 150K / 475K · Over threshold"
	if got != want {
		t.Fatalf("gauge = %q, want %q", got, want)
	}
}

func TestNarrowLiveActivityPagesToFinalOutput(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.ready = true
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 18})
	m.openDetails(protocol.Job{Live: &protocol.LiveTurn{Role: "developer"}})
	m.watch.snapshot = activity.Snapshot{ContextWarningTokens: 140000, Agents: []activity.Agent{
		{ID: "root", Title: "Dev", Context: &activity.Context{Used: 150000, Size: 475000},
			Tools: []activity.Tool{{Title: "Tool", Output: strings.Repeat("line\n", 20) + "final row"}}},
	}}
	m.watchKey("enter")
	m.watchKey("pgup")
	paused := ansi.Strip(m.View().Content)
	if !strings.Contains(paused, "Paused") || strings.Contains(paused, "final row") {
		t.Fatalf("expected paused output above the final row:\n%s", paused)
	}
	m.watchKey("pgdown")
	end := ansi.Strip(m.View().Content)
	if !strings.Contains(end, "Paused") || !strings.Contains(end, "final row") || !strings.Contains(end, "Over threshold") {
		t.Fatalf("expected final output and wrapped zone while paused:\n%s", end)
	}
}
