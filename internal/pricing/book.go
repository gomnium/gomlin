package pricing

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Model struct{ Provider, Model string }

// Rate describes one band of the provider's public table.
type Rate struct {
	Provider, Input, Output, CachedInput                     string
	CacheWrite5m, CacheWrite1h, CacheWrite30m, CacheWrite12h string
	MinContext, MaxContext                                   int64
	ExpiresAt                                                *time.Time
}

type quote struct {
	Input    string     `json:"input"`
	Output   string     `json:"output"`
	Read     string     `json:"cached_input,omitempty"`
	Write    string     `json:"write,omitempty"`
	Verified time.Time  `json:"verified_at"`
	Expires  *time.Time `json:"expires_at,omitempty"`
}

//go:embed standard-rates.json
var bundledQuotes []byte

type Book struct {
	mu     sync.RWMutex
	quotes map[string]quote
	dir    string
}

func OpenBook(dir string) *Book {
	b := &Book{dir: dir}
	if err := json.Unmarshal(bundledQuotes, &b.quotes); err != nil {
		panic(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "model-prices.json"))
	if err == nil {
		var cached map[string]quote
		if json.Unmarshal(data, &cached) == nil {
			for key, q := range cached {
				if q.valid() && !q.Verified.Before(b.quotes[key].Verified) {
					b.quotes[key] = q
				}
			}
		}
	}
	return b
}

func (q quote) valid() bool {
	if q.Verified.IsZero() || q.Input == "" || q.Output == "" {
		return false
	}
	for _, v := range []string{q.Input, q.Output, q.Read, q.Write} {
		if v != "" && !usd.MatchString("$"+v) {
			return false
		}
	}
	return true
}

var sources = map[string]string{
	"openai":    "https://developers.openai.com/api/docs/pricing.md",
	"anthropic": "https://platform.claude.com/docs/en/about-claude/pricing.md",
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,120}$`)

func pricesFrom(provider, doc string, now time.Time) map[string]quote {
	// Collect candidate spellings; the V1 parser validates section, units,
	// full table header, model, price and completeness of the context bands.
	names := map[string]bool{}
	for line := range strings.SplitSeq(doc, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") {
			continue
		}
		fields := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		name := strings.TrimSpace(fields[0])
		if (name == "Codex" || name == "ChatGPT" || name == "Search") && len(fields) > 1 {
			name = strings.TrimSpace(fields[1])
		}
		name, _, _ = strings.Cut(name, " (")
		if provider == "anthropic" {
			name = strings.NewReplacer(" ", "-", ".", "-").Replace(strings.ToLower(name))
		}
		if modelID.MatchString(name) {
			names[name] = true
		}
	}
	out := map[string]quote{}
	for name := range names {
		rows := standardRates(Model{provider, name}, doc)
		if len(rows) == 0 {
			continue
		}
		r := rows[0] // ACP supplies turn/session aggregates; context bands apply per API request.
		write := r.CacheWrite30m
		if provider == "anthropic" {
			write = r.CacheWrite5m
		}
		out[provider+"/"+name] = quote{r.Input, r.Output, r.CachedInput, write, now, r.ExpiresAt}
	}
	return out
}

func (b *Book) refresh(ctx context.Context, client *http.Client, provider, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/markdown")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	const limit = 1 << 20
	content, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if len(content) > limit {
		return errors.New("catalog exceeds 1 MiB")
	}
	rows := pricesFrom(provider, string(content), time.Now().UTC())
	if len(rows) == 0 {
		return errors.New("no supported standard pricing rows")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	maps.Copy(b.quotes, rows)
	data, err := json.Marshal(b.quotes)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(b.dir, ".model-prices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(b.dir, "model-prices.json"))
}

// Run refreshes in the background. Failures retain the last known rates.
func (b *Book) Run(ctx context.Context, report func(error)) {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		for provider, url := range sources {
			if err := b.refresh(ctx, client, provider, url); err != nil && ctx.Err() == nil {
				report(fmt.Errorf("%s pricing: %w", provider, err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Estimate fills only unpriced entries. Rates on completed sessions stay pinned.
func (b *Book) Estimate(e *Entry, provider string, overrides map[string]Rates) {
	u := &e.Usage
	if u.Cost != nil || !u.canPrice() {
		return
	}
	if r, ok := overrides[e.Model]; ok {
		v := Session(e.Role, e.Agent, e.Model, *u, &r)
		e.Usage, e.Estimated = v.Usage, v.Estimated
		return
	}
	if b == nil {
		return
	}
	b.mu.RLock()
	q, ok := b.quotes[provider+"/"+e.Model]
	b.mu.RUnlock()
	at := time.Now()
	if e.StartedAt > 0 {
		at = time.Unix(e.StartedAt, 0)
	}
	if !ok || (q.Expires != nil && !at.Before(*q.Expires)) {
		return
	}
	var amount float64
	for _, part := range []struct {
		count int64
		price string
	}{
		{u.Input - u.CachedInput - u.CachedWrite, q.Input}, {u.CachedInput, q.Read}, {u.CachedWrite, q.Write}, {u.Output, q.Output},
	} {
		if part.count == 0 {
			continue
		}
		price, err := strconv.ParseFloat(part.price, 64)
		if err != nil {
			return
		}
		amount += float64(part.count) * price / 1e6
	}
	u.Cost, u.Currency = &amount, "USD"
	e.Estimated = true
	e.RateDate = q.Verified.Format("2006-01-02")
}
