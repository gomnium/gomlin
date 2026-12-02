package pricing

import (
	"encoding/json"
	"math"
)

// Context is a gauge for one session. Costs in usage_update are cumulative for that session.
type Usage struct {
	HasInput       bool     `json:"has_input,omitempty"`
	HasOutput      bool     `json:"has_output,omitempty"`
	HasCacheRead   bool     `json:"has_cache_read,omitempty"`
	HasCacheWrite  bool     `json:"has_cache_write,omitempty"`
	CachedWrite    int64    `json:"cached_write,omitempty"`
	Incomplete     bool     `json:"incomplete_breakdown,omitempty"`
	EstimatedCost  bool     `json:"estimated_cost,omitempty"`
	Used           *int64   `json:"context_used,omitempty"`
	Size           *int64   `json:"context_size,omitempty"`
	Cost           *float64 `json:"cost,omitempty"`
	Currency       string   `json:"currency,omitempty"`
	TotalTokens    *int64   `json:"total_tokens,omitempty"`
	PartialTokens  bool     `json:"partial_tokens,omitempty"`
	BreakdownTotal bool     `json:"breakdown_total,omitempty"`
	Input          int64    `json:"input,omitempty"`
	Output         int64    `json:"output,omitempty"`
	HasTokens      bool     `json:"has_tokens"`
	CachedInput    int64    `json:"cached_input,omitempty"`
	Warning        bool     `json:"warning"`
}

func (u *Usage) Update(raw []byte, threshold int) {
	var ev struct {
		Used, Size *int64
		Cost       *struct {
			Amount   *float64
			Currency string
		}
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	if ev.Used != nil && *ev.Used >= 0 && ev.Size != nil && *ev.Size > 0 {
		u.Used, u.Size = ev.Used, ev.Size
		u.Warning = threshold > 0 && *ev.Used > int64(threshold)
	}
	if ev.Cost != nil && ev.Cost.Amount != nil && *ev.Cost.Amount >= 0 && !math.IsInf(*ev.Cost.Amount, 0) && ev.Cost.Currency != "" {
		u.EstimatedCost = false
		u.Cost = ev.Cost.Amount
		u.Currency = ev.Cost.Currency
	}
}
func (u *Usage) Turn(raw []byte) {
	var t struct {
		Total  *int64 `json:"totalTokens"`
		Write  *int64 `json:"cachedWriteTokens"`
		Input  *int64 `json:"inputTokens"`
		Cached *int64 `json:"cachedReadTokens"`
		Output *int64 `json:"outputTokens"`
	}
	if json.Unmarshal(raw, &t) != nil {
		u.PartialTokens, u.Incomplete = true, true
		return
	}
	valid := func(count *int64) bool {
		return count != nil && *count >= 0
	}
	hasInput, hasOutput := valid(t.Input), valid(t.Output)
	hasRead, hasWrite := valid(t.Cached), valid(t.Write)
	hasTotal := valid(t.Total)
	var input, output, cached, write int64
	if hasInput {
		input = *t.Input
	}
	if hasOutput {
		output = *t.Output
	}
	if hasRead {
		cached = *t.Cached
	}
	if hasWrite {
		write = *t.Write
	}
	hasBreakdown := hasInput && hasOutput
	if hasTotal || hasBreakdown {
		count := input + output
		if hasTotal {
			count = *t.Total
		} else {
			u.BreakdownTotal = true
		}
		if u.TotalTokens != nil {
			count += *u.TotalTokens
		}
		u.TotalTokens = &count
	} else {
		u.PartialTokens = true
	}

	// Some adapters separate cached reads and writes from input. Use the
	// reported total to reconcile them before applying per-input rates.
	if hasBreakdown && hasTotal && *t.Total-output-input == cached+write {
		input += cached + write
	}
	u.HasTokens = u.HasTokens || hasBreakdown
	if !hasBreakdown || (t.Cached != nil && !hasRead) || (t.Write != nil && !hasWrite) ||
		cached > input || write > input-cached {
		u.Incomplete = true
	}
	u.HasInput = u.HasInput || hasInput
	u.HasOutput = u.HasOutput || hasOutput
	u.HasCacheRead = u.HasCacheRead || hasRead
	u.HasCacheWrite = u.HasCacheWrite || hasWrite
	u.Input += input
	u.Output += output
	u.CachedInput += cached
	u.CachedWrite += write
}

// canPrice also detects older sessions in which only some turns had a breakdown.
func (u Usage) canPrice() bool {
	return u.HasTokens && !u.Incomplete && u.Input >= 0 && u.Output >= 0 &&
		u.CachedInput >= 0 && u.CachedInput <= u.Input &&
		u.CachedWrite >= 0 && u.CachedWrite <= u.Input-u.CachedInput &&
		(u.TotalTokens == nil || *u.TotalTokens-u.Output == u.Input)
}
