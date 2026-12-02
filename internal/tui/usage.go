package tui

import (
	"fmt"

	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
)

func tokenLabel(t pricing.Total, showPartial bool) string {
	if t.TokenSessions == 0 {
		return "—"
	}
	n := t.Tokens
	var amount string
	switch {
	case n >= 1000000000:
		amount = fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1000000:
		amount = fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		amount = fmt.Sprintf("%.1fK", float64(n)/1e3)
	default:
		amount = fmt.Sprint(n)
	}
	if t.FromBreakdown {
		amount = "≈" + amount
	}
	if showPartial && (t.MissingTokens > 0 || t.PartialTokens) {
		amount += "+?"
	}
	return amount
}

func ticketUsageLabels(j protocol.Job, showPartial bool) (string, string) {
	entries := j.Sessions
	if j.Live != nil {
		// Add the active turn once. Overview also fills j.Usage with the last
		// completed session when idle, which is already in the ledger.
		entries = append(entries[:len(entries):len(entries)], pricing.Entry{Usage: j.Usage, Estimated: j.Usage.EstimatedCost})
	}
	total := pricing.Sum(entries)
	cost := "—"
	switch len(total.Amounts) {
	case 0:
		return tokenLabel(total, showPartial), cost
	case 1:
		for currency, amount := range total.Amounts {
			cost = fmt.Sprintf("%s %.2f", clean(currency), amount)
			if amount > 0 && amount < 0.01 {
				cost = clean(currency) + " <0.01"
			}
		}
	default:
		cost = fmt.Sprintf("%d currencies", len(total.Amounts))
	}
	if total.Estimated {
		cost = "≈" + cost
	}
	if showPartial && total.Unpriced > 0 {
		cost += "+?"
	}
	return tokenLabel(total, showPartial), cost
}
