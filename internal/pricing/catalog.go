package pricing

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	openAISimple    = "Model|Input|Output|Cached input"
	openAISplit     = "Model|Short context input|Short context output|Short context cached input|Short context 30m write|Short context 12h write|Long context input|Long context output|Long context cached input|Long context 30m write|Long context 12h write"
	openAICategory  = "Category|Model|Input|Output|Cached input|30m write|12h write"
	anthropicHeader = "Model|Base input tokens|5m cache writes|1h cache writes|Cache hits and refreshes|Output tokens"
)

var sections = map[string]string{
	"### Standard pricing data": "standard", "### Fast pricing data": "fast", "### Batch pricing data": "batch", "### Flex pricing data": "flex",
}
var contextNote = regexp.MustCompile(`Short context: ≤([1-9][0-9]*)K input tokens\. Long context: >([1-9][0-9]*)K input tokens\.`)
var claudeBand = regexp.MustCompile(`^\(for prompts (up to|over) ([0-9,]+) tokens\)$`)
var usd = regexp.MustCompile(`^\$([0-9]+(?:\.[0-9]{1,12})?)$`)
var perMillion = regexp.MustCompile(` / MTok(?:<sup>[0-9]+</sup>)?$`)

func threshold(document string) int64 {
	m := contextNote.FindAllStringSubmatch(document, -1)
	if len(m) == 0 || m[0][1] != m[0][2] {
		return 0
	}
	for _, bound := range m[1:] {
		if bound[1] != m[0][1] || bound[2] != m[0][2] {
			return 0
		}
	}
	n, err := strconv.ParseInt(m[0][1], 10, 32)
	if err != nil {
		return 0
	}
	return n * 1000
}

// Recognize only direct token-price tables and exact model IDs.
// An incomplete or changed table cannot displace saved ranges for its tier.
func standardRates(model Model, document string) []Rate {
	var rows []Rate
	tier, header := "", ""
	limit := threshold(document)
	if model.Provider == "openai" && !strings.Contains(document, "Prices per 1M tokens.") {
		return nil
	}
	var expiry *time.Time
	if model.Provider == "openai" {
		// Until a provider supplies a time zone, stop using the offer at the start
		// of the named day (UTC), rather than extend its price past a known boundary.
		name := regexp.QuoteMeta(strings.ReplaceAll(model.Model, "-", " "))
		normalized := strings.ReplaceAll(strings.ToLower(document), "-", " ")
		promotion := regexp.MustCompile(`\b` + name + `[’']s promotional pricing`)
		if match := promotion.FindStringIndex(normalized); match != nil {
			date := promoDate.FindStringSubmatch(normalized[match[1]:])
			if len(date) == 0 {
				return nil
			}
			end, err := time.Parse("January 2, 2006", date[1])
			if err != nil {
				return nil
			}
			expiry = &end
		}
	}
	for line := range strings.SplitSeq(document, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			tier, header = "", ""
			if model.Provider == "openai" {
				tier = sections[line]
				if line == "### Pricing Table data" {
					tier = "category"
				}
			} else if model.Provider == "anthropic" && line == "## Model pricing" {
				tier = "standard"
			}
			continue
		}
		if tier == "" || !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if cells[0] == "Model" || cells[0] == "Category" {
			header = strings.Join(cells, "|")
			continue
		}
		rowTier := tier
		if tier == "category" {
			if header != openAICategory || len(cells) != 7 || (cells[0] != "Codex" && cells[0] != "ChatGPT" && cells[0] != "Search") {
				continue
			}
			rowTier = "standard"
			cells = cells[1:]
		}
		name, qualifier, _ := strings.Cut(cells[0], " (")
		if model.Provider == "anthropic" {
			name = strings.NewReplacer(" ", "-", ".", "-").Replace(strings.ToLower(name))
		}
		if name != model.Model {
			continue
		}
		if rowTier != "standard" {
			continue
		}
		parsed := parseRow(Rate{Provider: model.Provider, ExpiresAt: expiry}, header, qualifier, cells[1:], limit)
		if len(parsed) == 0 {
			return nil
		}
		rows = append(rows, parsed...)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].MinContext < rows[j].MinContext })
	if !completeBands(rows) {
		return nil
	}
	return rows
}

var promoDate = regexp.MustCompile(`^ is available until ([a-z]+ [0-9]{1,2}, [0-9]{4})\.`)

func completeBands(rows []Rate) bool {
	var next int64
	for i, r := range rows {
		if r.MinContext != next || r.Input == "" || r.Output == "" {
			return false
		}
		if r.MaxContext == 0 {
			return i == len(rows)-1
		}
		next = r.MaxContext + 1
	}
	return false
}

func parseRow(r Rate, header, qualifier string, values []string, limit int64) []Rate {
	for i, cell := range values {
		if r.Provider == "anthropic" {
			if !perMillion.MatchString(cell) {
				return nil
			}
			cell = perMillion.ReplaceAllString(cell, "")
		}
		if cell == "-" {
			values[i] = ""
			continue
		}
		n := usd.FindStringSubmatch(cell)
		if n == nil {
			return nil
		}
		values[i] = n[1]
	}

	switch {
	case r.Provider == "openai" && qualifier == "" && header == openAISimple && len(values) == 3:
		r.Input, r.Output, r.CachedInput = values[0], values[1], values[2]
	case r.Provider == "openai" && header == openAISplit && len(values) == 10 && limit > 0 && (qualifier == "" || qualifier == fmt.Sprintf("<%dK context length)", limit/1000)):
		bands := make([]Rate, 2)
		for i := range bands {
			band := r
			v := values[i*5:]
			band.Input, band.Output, band.CachedInput, band.CacheWrite30m, band.CacheWrite12h = v[0], v[1], v[2], v[3], v[4]
			if i == 0 {
				band.MaxContext = limit
			} else {
				band.MinContext = limit + 1
			}
			bands[i] = band
		}
		return bands
	case r.Provider == "openai" && qualifier == "" && header == openAICategory && len(values) == 5:
		r.Input, r.Output, r.CachedInput, r.CacheWrite30m, r.CacheWrite12h = values[0], values[1], values[2], values[3], values[4]
	case r.Provider == "anthropic" && header == anthropicHeader && len(values) == 5:
		r.Input, r.CacheWrite5m, r.CacheWrite1h, r.CachedInput, r.Output = values[0], values[1], values[2], values[3], values[4]
		if qualifier != "" && !strings.HasPrefix(qualifier, "[limited availability](") {
			bounds := claudeBand.FindStringSubmatch("(" + qualifier)
			if bounds == nil {
				return nil
			}
			n, err := strconv.ParseInt(strings.ReplaceAll(bounds[2], ",", ""), 10, 32)
			if err != nil || n <= 0 {
				return nil
			}
			if bounds[1] == "up to" {
				r.MaxContext = n
			} else {
				r.MinContext = n + 1
			}
		}
	default:
		return nil
	}
	return []Rate{r}
}
