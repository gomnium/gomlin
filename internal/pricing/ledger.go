package pricing

// Rates are optional estimates in currency units per million tokens.
type Rates struct {
	Currency    string   `json:"currency" koanf:"currency"`
	Input       float64  `json:"input" koanf:"input"`
	Output      float64  `json:"output" koanf:"output"`
	CachedInput *float64 `json:"cached_input,omitempty" koanf:"cached_input"`
}
type Entry struct {
	RateDate      string `json:"rate_date,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	StartedAt     int64  `json:"started_at,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	Decision      string `json:"decision,omitempty"`
	Message       string `json:"message,omitempty"`
	RepairTrigger string `json:"repair_trigger,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	Role          string `json:"role"`
	Agent         string `json:"agent"`
	Model         string `json:"model,omitempty"`
	Usage         Usage  `json:"usage"`
	Estimated     bool   `json:"estimated,omitempty"`
}

func Session(role, agent, model string, u Usage, rates *Rates) Entry {
	e := Entry{Role: role, Agent: agent, Model: model, Usage: u}
	if u.Cost != nil || rates == nil || rates.Currency == "" || !u.canPrice() {
		return e
	}
	cost := (float64(u.Input)*rates.Input + float64(u.Output)*rates.Output) / 1e6
	if rates.CachedInput != nil && u.CachedInput <= u.Input {
		cost += float64(u.CachedInput) * (*rates.CachedInput - rates.Input) / 1e6
	}
	e.Usage.Cost = &cost
	e.Usage.Currency = rates.Currency
	e.Estimated = true
	return e
}

type Total struct {
	Tokens        int64              `json:"tokens"`
	TokenSessions int                `json:"token_sessions"`
	MissingTokens int                `json:"missing_token_sessions"`
	PartialTokens bool               `json:"partial_tokens,omitempty"`
	FromBreakdown bool               `json:"tokens_from_breakdown,omitempty"`
	Amounts       map[string]float64 `json:"amounts"`
	Estimated     bool               `json:"estimated"`
	Unpriced      int                `json:"unpriced_sessions"`
}

func Sum(entries []Entry) Total {
	t := Total{Amounts: map[string]float64{}}
	for _, e := range entries {
		t.PartialTokens = t.PartialTokens || e.Usage.PartialTokens
		switch {
		case e.Usage.TotalTokens != nil:
			t.Tokens += *e.Usage.TotalTokens
			t.FromBreakdown = t.FromBreakdown || e.Usage.BreakdownTotal
			t.TokenSessions++
		case e.Usage.HasTokens:
			t.Tokens += e.Usage.Input + e.Usage.Output
			t.TokenSessions++
			t.FromBreakdown = true
		default:
			t.MissingTokens++
		}
		if e.Usage.Cost == nil {
			t.Unpriced++
			continue
		}
		t.Amounts[e.Usage.Currency] += *e.Usage.Cost
		t.Estimated = t.Estimated || e.Estimated
	}
	return t
}
