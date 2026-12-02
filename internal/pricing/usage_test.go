package pricing

import "testing"

func TestACPBeforeEstimateAndUnknownCosts(t *testing.T) {
	var u Usage
	u.Update([]byte(`{"used":75,"size":100,"cost":{"amount":0,"currency":"USD"}}`), 70)
	u.Turn([]byte(`{"inputTokens":500,"outputTokens":100}`))
	r := Rates{Currency: "USD", Input: 2, Output: 10}
	actual := Session("review", "adapter", "m", u, &r)
	if !u.Warning || actual.Estimated || actual.Usage.Cost == nil || *actual.Usage.Cost != 0 {
		t.Fatal(actual)
	}
	u.Cost = nil
	est := Session("dev", "adapter", "m", u, &r)
	sum := Sum([]Entry{actual, est, {}})
	if !sum.Estimated || sum.Unpriced != 1 || sum.Amounts["USD"] != 0.002 {
		t.Fatal(sum)
	}
}

func TestTurnTotalsAndSavedCoverage(t *testing.T) {
	var u Usage
	u.Turn([]byte(`{"inputTokens":10,"outputTokens":2,"cachedReadTokens":8,"totalTokens":20}`))
	u.Turn([]byte(`{"inputTokens":10,"outputTokens":2,"cachedReadTokens":8,"totalTokens":12}`))
	if u.Input != 28 || u.Output != 4 || u.CachedInput != 16 || u.TotalTokens == nil || *u.TotalTokens != 32 {
		t.Fatal(u)
	}
	var zero Usage
	zero.Turn([]byte(`{"totalTokens":0}`))
	old := Entry{Usage: Usage{Input: 5, Output: 6, HasTokens: true}}
	total := Sum([]Entry{{Usage: u}, old, {Usage: zero}, {}})
	if total.Tokens != 43 || total.TokenSessions != 3 || total.MissingTokens != 1 || !total.FromBreakdown || total.Unpriced != 4 {
		t.Fatal(total)
	}
}
