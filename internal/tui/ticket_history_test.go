package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestTicketDialogDefaultTabsAndActions(t *testing.T) {
	for _, status := range []string{"blocked", "closed", "merged", "running", "needs input", "ready to merge"} {
		t.Run(status, func(t *testing.T) {
			m := New(t.Context(), nil, DefaultTheme())
			j := protocol.Job{Status: status}
			if status == "blocked" {
				j.Detail = "Requested command: make verify\nGomlin policy: command requires approval"
			}
			m.openDetails(j)
			if !m.watch.history {
				t.Fatal("idle ticket must open on History")
			}
			_, body, footer := m.watchPanel(90, 24)
			if !strings.Contains(body, "No saved sessions") || !strings.Contains(footer, "← Live · → History") {
				t.Fatal(body, footer)
			}
			if status == "blocked" {
				if !strings.Contains(body, j.Detail) || !strings.Contains(footer, "R Request changes") {
					t.Fatal(body, footer)
				}
				m.key(tea.KeyPressMsg{Code: 'R', Text: "R"})
				if m.page != "answer" || m.action != "changes" {
					t.Fatal("request changes did not open feedback")
				}
			}
			if status == "needs input" {
				m.key(tea.KeyPressMsg{Code: 'E', Text: "E"})
				if m.page != "answer" || m.action != "answer" {
					t.Fatal("answer did not open feedback")
				}
			}
			j.Live = &protocol.LiveTurn{Role: "reviewer"}
			m.openDetails(j)
			if m.watch.history {
				t.Fatal("live ticket must open on Live activity")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyRight})
			m.key(tea.KeyPressMsg{Code: tea.KeyRight})
			m.key(tea.KeyPressMsg{Code: 'h', Text: "h"})
			m.key(tea.KeyPressMsg{Code: tea.KeyTab})
			if !m.watch.history {
				t.Fatal("Right must select History and H and Tab must leave it selected")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyLeft})
			m.key(tea.KeyPressMsg{Code: tea.KeyLeft})
			if m.watch.history {
				t.Fatal("Left must select Live activity")
			}
		})
	}
}

func TestTicketHistorySelectionSurvivesRefreshAndResize(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	j := protocol.Job{ID: 77, Status: "merged"}
	for i := 1; i <= 18; i++ {
		j.Sessions = append(j.Sessions, pricing.Entry{SessionID: fmt.Sprintf("full-session-id-%d", i), Role: "reviewer"})
	}
	m.openDetails(j)
	for range 16 {
		m.key(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyUp})
	j.Sessions = append(j.Sessions, pricing.Entry{SessionID: "newest-session", Role: "developer"})
	j.Live = &protocol.LiveTurn{Role: "developer"}
	m.receive(result{kind: "overview", value: protocol.Overview{Jobs: []protocol.Job{j}}})
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 16})
	if !m.watch.history || m.historyIndex() != 2 {
		t.Fatal("refresh or resize moved selection")
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "#3") || !strings.Contains(plain, "Session Role") || !strings.Contains(plain, "Result") || strings.Contains(plain, "Duration") {
		t.Fatal(plain)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "full-session-id-3") {
		t.Fatal(plain)
	}
	j.Sessions = append(j.Sessions, pricing.Entry{SessionID: "later-session"})
	m.receive(result{kind: "overview", value: protocol.Overview{Jobs: []protocol.Job{j}}})
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.page != "details" || m.watch.sessionDetails || m.historyIndex() != 2 {
		t.Fatal("Esc did not restore the same row")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.page != "" {
		t.Fatal("second Esc did not close the ticket")
	}
}

func TestTicketHistorySummaryRowsAndSessionDetails(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	limit, tokens, zero, estimate := 2, int64(1400000), 0.0, 0.54
	j := protocol.Job{
		Issue: 77, Status: "merged", Rounds: 1, RepairLimit: &limit, MR: 91, MRURL: "https://example.test/merge_requests/91",
		Sessions: []pricing.Entry{
			{Role: "developer", Outcome: "Turn completed"},
			{Role: "developer", Agent: "test-agent", Model: "test-model", SessionID: "full-repair-session-id", StartedAt: 300, DurationMS: 1250, Outcome: "Completed",
				Decision: "done", Message: "Replaced the failing check.", RepairTrigger: "Changes requested: reproduce the failing check.",
				RateDate: "2026-09-01", Estimated: true, Usage: pricing.Usage{TotalTokens: &tokens, Cost: &estimate, Currency: "USD"}},
			{Role: "reviewer", Outcome: "Approved", Decision: "done", Message: "Approved after reading the change.", Usage: pricing.Usage{Cost: &zero, Currency: "EUR"}},
		},
	}
	m.openDetails(j)
	_, body, footer := m.watchPanel(100, 27)
	plain := ansi.Strip(body)
	for _, want := range []string{"Merged · MR !91 · 1 of 2 repairs used", "3 sessions · 1.4M+? tokens", "≈USD 0.54", "EUR 0", "Cost available for 2 of 3 sessions", "Approved", "Repair · Completed", "Duration", "Tokens", "Cost"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q:\n%s", want, plain)
		}
	}
	if strings.Count(plain, "MR !91") != 1 || !strings.Contains(body, ansi.SetHyperlink(j.MRURL)) || strings.Contains(plain, j.MRURL) || !strings.Contains(footer, "U URL") {
		t.Fatal(body, footer)
	}
	if strings.Index(plain, "#3") > strings.Index(plain, "#2") || strings.Index(plain, "#2") > strings.Index(plain, "#1") {
		t.Fatal(plain)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	if rendered := m.View().Content; !strings.Contains(rendered, ansi.SetHyperlink(j.MRURL)+"MR !91"+ansi.ResetHyperlink()) {
		t.Fatal(rendered)
	}
	m.key(tea.KeyPressMsg{Code: 'u', Text: "u"})
	_, body, _ = m.watchPanel(100, 27)
	if !strings.Contains(ansi.Strip(body), j.MRURL) {
		t.Fatal(body)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.key(tea.KeyPressMsg{Code: tea.KeyDown})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, body, _ = m.watchPanel(100, 42)
	for _, want := range []string{"full-repair-session-id", "test-agent", "test-model", "1.25s", "Context  — / —", "Tokens  1400000", "Estimated from model rates (2026-09-01)", "Changes requested: reproduce the failing check.", "Replaced the failing check."} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q:\n%s", want, body)
		}
	}
	legacy := historyDetails(j.Sessions[0], 0)
	if strings.Contains(legacy, "Repair") || !strings.Contains(legacy, "Completed") || !strings.Contains(legacy, "Duration  —") {
		t.Fatal(legacy)
	}
}

func TestTicketHistoryDetailsPageDownAndBack(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 20})
	message := ""
	for i := 1; i <= 30; i++ {
		message += fmt.Sprintf("Decision line %02d\n", i)
	}
	m.openDetails(protocol.Job{
		MR: 91, MRURL: "https://example.test/" + strings.Repeat("project/", 10) + "merge_requests/91",
		Sessions: []pricing.Entry{{Message: strings.TrimSpace(message)}},
	})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	w, h := m.dimensions()
	_, first, _ := m.watchPanel(w, h)
	if !strings.Contains(first, "Session ID") {
		t.Fatal(first)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyPgDown})
	_, second, _ := m.watchPanel(w, h)
	if !strings.Contains(second, "Decision line") || strings.Contains(second, "Session ID") {
		t.Fatal(second)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyPgUp})
	_, back, _ := m.watchPanel(w, h)
	if back != first {
		t.Fatal(back)
	}
}

func TestTicketHistoryDetailsShowPartialTokenBreakdown(t *testing.T) {
	for _, tt := range []struct{ raw, want string }{
		{`{"totalTokens":42,"inputTokens":0}`, "Input 0 · Output — · Cache read — · Cache write —"},
		{`{"outputTokens":0,"cachedReadTokens":0,"cachedWriteTokens":2}`, "Input — · Output 0 · Cache read 0 · Cache write 2"},
		{`{"inputTokens":4,"cachedReadTokens":-1}`, "Input 4 · Output — · Cache read — · Cache write —"},
	} {
		var u pricing.Usage
		u.Turn([]byte(tt.raw))
		b, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		var saved pricing.Usage
		if err := json.Unmarshal(b, &saved); err != nil {
			t.Fatal(err)
		}
		s := pricing.Session("developer", "agent", "model", saved, &pricing.Rates{Currency: "USD", Input: 1, Output: 1})
		if s.Usage.Cost != nil {
			t.Fatal("estimated cost from a partial breakdown")
		}
		details := historyDetails(s, 0)
		if !strings.Contains(details, tt.want) {
			t.Fatalf("missing %q in %s", tt.want, details)
		}
	}
}

func TestTicketHistoryMixedTurnTokenCoverage(t *testing.T) {
	for _, turns := range [][]string{
		{`{"totalTokens":100}`, `{"inputTokens":20}`},
		{`{"inputTokens":20}`, `{"totalTokens":100}`},
		{`{"totalTokens":100}`, `{}`},
	} {
		var u pricing.Usage
		for _, turn := range turns {
			u.Turn([]byte(turn))
		}
		raw, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		var saved pricing.Usage
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		m := New(t.Context(), nil, DefaultTheme())
		m.openDetails(protocol.Job{Sessions: []pricing.Entry{{Usage: saved}}})
		_, body, _ := m.watchPanel(100, 27)
		if strings.Count(body, "100+?") != 2 {
			t.Fatalf("want a partial total in summary and row for %v:\n%s", turns, body)
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
		_, body, _ = m.watchPanel(100, 27)
		if !strings.Contains(body, "Tokens  100+?") {
			t.Fatal(body)
		}
	}
}

func TestTicketHistoryMergeRequestURLCanScrollToEnd(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 12})
	const suffix = "the-final-url-segment"
	target := "https://example.test/" + strings.Repeat("project/", 80) + suffix
	m.openDetails(protocol.Job{MR: 91, MRURL: target, Sessions: []pricing.Entry{{SessionID: "selected-session"}}})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.key(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if !strings.Contains(m.View().Content, "https://example.test/") {
		t.Fatal("URL start not visible")
	}
	for range 100 {
		m.key(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if content := ansi.Strip(m.View().Content); !strings.Contains(content, "url-segment") {
		t.Fatalf("URL suffix unreachable:\n%s", content)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.watch.sessionDetails || m.historyIndex() != 0 {
		t.Fatal("closing the URL lost the selected session details")
	}
}

func TestTicketHistoryMergeRequestURLConsumesEnter(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.openDetails(protocol.Job{
		MR: 91, MRURL: "https://example.test/merge_requests/91",
		Sessions: []pricing.Entry{{SessionID: "selected-session"}, {SessionID: "newer-session"}},
	})
	m.key(tea.KeyPressMsg{Code: tea.KeyDown})
	m.key(tea.KeyPressMsg{Code: 'u', Text: "u"})
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.page != "details" || m.watch.showURL || m.watch.sessionDetails || m.historyIndex() != 0 {
		t.Fatal("Esc from URL did not return to the selected History row")
	}
}

func TestTicketHistoryBlockerCanScrollWithPartialPricing(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 12})
	cost, limit := 0.54, 2
	m.openDetails(protocol.Job{
		Status: "blocked", Rounds: 1, RepairLimit: &limit,
		MR: 91, MRURL: "https://example.test/merge_requests/91",
		Detail:   "Requested command:\nmake verify\nGomlin policy:\ncommand requires approval",
		Sessions: []pricing.Entry{{Role: "developer", Usage: pricing.Usage{Cost: &cost, Currency: "USD"}}, {Role: "reviewer"}},
	})
	m.key(tea.KeyPressMsg{Code: tea.KeyDown})
	first := ansi.Strip(m.View().Content)
	var pages strings.Builder
	for range 12 {
		content := ansi.Strip(m.View().Content)
		if !strings.Contains(content, "Role      Result") || !strings.Contains(content, "#1") {
			t.Fatalf("scrolling hid the selected session:\n%s", content)
		}
		pages.WriteString(content)
		m.key(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	for _, want := range []string{"0.54", "Cost available for 1 of 2", "Requested command:", "make verify", "Gomlin policy:", "command requires approval"} {
		if !strings.Contains(pages.String(), want) {
			t.Errorf("%q was unreachable while scrolling", want)
		}
	}
	for range 12 {
		m.key(tea.KeyPressMsg{Code: tea.KeyPgUp})
	}
	if back := ansi.Strip(m.View().Content); back != first {
		t.Fatalf("PgUp did not restore the initial view:\n%s", back)
	}
}

func TestTicketHistoryShowsMergeRequestOnceForBlockers(t *testing.T) {
	for _, test := range []struct {
		name, detail, want string
	}{
		{"merge target", "The merge request merged into release instead of main", "The merge request merged into release instead of main"},
		{"failed pipeline", "merge request pipeline failed for abc123", "pipeline failed for abc123"},
		{"saved failed pipeline", "MR !91 pipeline failed for abc123", "pipeline failed for abc123"},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := New(t.Context(), nil, DefaultTheme())
			j := protocol.Job{
				Status: "blocked", MR: 91, MRURL: "https://example.test/merge_requests/91",
				Detail: test.detail,
			}
			m.openDetails(j)
			_, body, _ := m.watchPanel(100, 27)
			plain := ansi.Strip(body)
			if strings.Count(plain, "MR !91") != 1 ||
				!strings.Contains(body, ansi.SetHyperlink(j.MRURL)+"MR !91"+ansi.ResetHyperlink()) ||
				!strings.Contains(plain, test.want) {
				t.Fatal(body)
			}
		})
	}
}
