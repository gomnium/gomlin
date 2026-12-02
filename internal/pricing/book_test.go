package pricing

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCatalogEstimatesAndLedgerCoverage(t *testing.T) {
	b := OpenBook(t.TempDir())
	var u Usage
	u.Turn([]byte(`{"inputTokens":100000,"cachedReadTokens":80000,"outputTokens":1000,"totalTokens":101000}`))
	e := Entry{Model: "gpt-6.2-sol", Usage: u}
	b.Estimate(&e, "openai", nil)
	// 20k ordinary inputs, 80k cache reads, 1k outputs at V1's base rates.
	if !e.Estimated || e.RateDate == "" || e.Usage.Cost == nil || math.Abs(*e.Usage.Cost-0.058) > 1e-10 {
		t.Fatal(e)
	}
	before := *e.Usage.Cost
	b.Estimate(&e, "openai", map[string]Rates{e.Model: {Currency: "GBP", Input: 1000, Output: 1000}})
	if *e.Usage.Cost != before || e.Usage.Currency != "USD" {
		t.Fatal(e)
	}
	var unknown Usage
	unknown.Turn([]byte(`{"totalTokens":300}`))
	unknown.Turn([]byte(`{"inputTokens":10,"outputTokens":5}`))
	missing := Entry{Model: e.Model, Usage: unknown}
	b.Estimate(&missing, "openai", nil)
	zero := 0.0
	actual := Entry{Model: e.Model, Usage: Usage{Cost: &zero, Currency: "USD"}}
	b.Estimate(&actual, "openai", nil)
	total := Sum([]Entry{actual, missing, e})
	if total.Unpriced != 1 || total.Amounts["USD"] != before || actual.Estimated || actual.Usage.Cost != &zero {
		t.Fatal(total)
	}
	custom := Entry{Model: "custom", Usage: u}
	b.Estimate(&custom, "custom", map[string]Rates{"custom": {Currency: "EUR", Input: 1, Output: 2}})
	if !custom.Estimated || custom.Usage.Currency != "EUR" {
		t.Fatal(custom)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefreshReloadAndLastKnownPrices(t *testing.T) {
	dir := t.TempDir()
	b := OpenBook(dir)
	doc := "## Model pricing\n| Model | Base input tokens | 5m cache writes | 1h cache writes | Cache hits and refreshes | Output tokens |\n|Claude Test 9.1|$2 / MTok|$2.50 / MTok|$4 / MTok|$0.10 / MTok|$10 / MTok|"
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != sources["anthropic"] || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(doc)), Header: make(http.Header)}, nil
	})}
	if err := b.refresh(context.Background(), client, "anthropic", sources["anthropic"]); err != nil {
		t.Fatal(err)
	}
	doc = "page changed"
	if err := b.refresh(context.Background(), client, "anthropic", sources["anthropic"]); err == nil {
		t.Fatal("malformed refresh replaced cache")
	}
	var u Usage
	u.Turn([]byte(`{"inputTokens":1000,"outputTokens":100,"cachedReadTokens":500,"cachedWriteTokens":200,"totalTokens":1800}`))
	entry := Entry{Model: "claude-test-9-1", Usage: u}
	OpenBook(dir).Estimate(&entry, "anthropic", nil)
	if !entry.Estimated || entry.Usage.Cost == nil || math.Abs(*entry.Usage.Cost-0.00355) > 1e-10 {
		t.Fatal(entry)
	}
	bad := Entry{Model: "claude-test", Usage: u}
	b.Estimate(&bad, "anthropic", nil)
	if bad.Usage.Cost != nil {
		t.Fatal(bad)
	}
}

func TestReadStandardOpenAIColumns(t *testing.T) {
	doc := "Prices per 1M tokens.\n### Standard pricing data\n|Model|Input|Output|Cached input|\n|gpt-test|$2|$9|$0.5|\n### Fast pricing data\n|Model|Input|Output|Cached input|\n|gpt-test|$10|$90|$5|"
	rows := pricesFrom("openai", doc, time.Now())
	r := rows["openai/gpt-test"]
	if len(rows) != 1 || r.Input != "2" || r.Output != "9" || r.Read != "0.5" {
		t.Fatal(rows)
	}
}
