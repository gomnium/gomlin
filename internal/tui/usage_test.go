package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestTicketLabelsHandleMissingLiveAndActualZero(t *testing.T) {
	n := int64(1500)
	price := 0.0
	u := pricing.Usage{TotalTokens: &n, Cost: &price, Currency: "USD"}
	j := protocol.Job{Usage: u, Sessions: []pricing.Entry{{Usage: u}, {}}}
	if tokens, cost := ticketUsageLabels(j, true); tokens != "1.5K+?" || cost != "USD 0.00+?" {
		t.Fatal(tokens, cost)
	}
	j.Live = &protocol.LiveTurn{}
	if tokens, cost := ticketUsageLabels(j, true); tokens != "3.0K+?" || cost != "USD 0.00+?" {
		t.Fatal(tokens, cost)
	}
	if tokens, cost := ticketUsageLabels(protocol.Job{}, true); tokens != "—" || cost != "—" {
		t.Fatal(tokens, cost)
	}
}

func TestOverviewUsage(t *testing.T) {
	estimate, zero := 0.56, 0.0
	tokens := int64(1500)
	m := New(t.Context(), nil, DefaultTheme())
	m.h = 24
	m.status.Jobs = []protocol.Job{
		{Issue: 1, Sessions: []pricing.Entry{{Usage: pricing.Usage{
			HasTokens: true, Input: 1200000, Output: 100000, Cost: &estimate, Currency: "USD",
		}, Estimated: true}, {}}},
		{Issue: 2, Sessions: []pricing.Entry{{Usage: pricing.Usage{
			TotalTokens: &tokens, Cost: &zero, Currency: "USD",
		}}, {}}},
		{Issue: 3},
	}

	m.w = 120
	wide, _ := m.dashboard()
	wide = ansi.Strip(wide)
	for _, want := range []string{"≈1.3M     ≈USD 0.56", "1.5K      USD 0.00", "—         —"} {
		if !strings.Contains(wide, want) || strings.Contains(wide, "+?") {
			t.Fatalf("wide Overview should show %q and omit partial markers:\n%s", want, wide)
		}
	}

	m.w = 55
	for row, want := range []string{
		"Selected · Tokens ≈1.3M · Cost ≈USD 0.56",
		"Selected · Tokens 1.5K · Cost USD 0.00",
		"Selected · Tokens — · Cost —",
	} {
		m.row = row
		narrow, _ := m.dashboard()
		narrow = ansi.Strip(narrow)
		if !strings.Contains(narrow, want) || strings.Contains(narrow, "+?") {
			t.Fatalf("narrow Overview should show %q and omit partial markers:\n%s", want, narrow)
		}
	}

	if history := historyUsage(m.status.Jobs[0].Sessions); !strings.Contains(history, "≈1.3M+? tokens · ≈USD 0.56") {
		t.Fatalf("History detail lost partial markers:\n%s", history)
	}
}

func TestLiveAndHistoryDashboardUsage(t *testing.T) {
	liveTokens := int64(4700000)
	liveCost, savedCost := 2.60, 0.56
	m := New(t.Context(), nil, DefaultTheme())
	m.h = 24
	m.status.Jobs = []protocol.Job{
		{Issue: 80, Status: "running", Live: &protocol.LiveTurn{}, Sessions: []pricing.Entry{{}},
			Usage: pricing.Usage{TotalTokens: &liveTokens, Cost: &liveCost, Currency: "USD", EstimatedCost: true}},
		{Issue: 74, Status: "merged", Sessions: []pricing.Entry{{Usage: pricing.Usage{
			HasTokens: true, Input: 1200000, Output: 100000, Cost: &savedCost, Currency: "USD",
		}, Estimated: true}, {}}},
	}

	for _, tc := range []struct {
		name  string
		tab   int
		width int
		want  string
	}{
		{"live wide", 1, 120, "4.7M      ≈USD 2.60"},
		{"live narrow", 1, 55, "Selected · Tokens 4.7M · Cost ≈USD 2.60"},
		{"history wide", 2, 120, "≈1.3M     ≈USD 0.56"},
		{"history narrow", 2, 55, "Selected · Tokens ≈1.3M · Cost ≈USD 0.56"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.tab, m.w = tc.tab, tc.width
			view, _ := m.dashboard()
			view = ansi.Strip(view)
			if !strings.Contains(view, tc.want) || strings.Contains(view, "+?") {
				t.Fatalf("expected %q and no partial markers:\n%s", tc.want, view)
			}
		})
	}

	m.openDetails(m.status.Jobs[1])
	detail, _ := m.historyOverview(90, 24)
	for _, want := range []string{
		"≈1.3M+? tokens · ≈USD 0.56",
		"Cost available for 1 of 2 sessions",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("expected %q in ticket detail:\n%s", want, detail)
		}
	}
}
