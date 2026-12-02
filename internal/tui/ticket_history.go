package tui

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/table"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
)

func (m *Model) refreshTicket(j protocol.Job) {
	i := m.watch.session
	if i >= 0 && i < len(m.job.Sessions) {
		old := m.job.Sessions[i]
		same := func(s pricing.Entry) bool {
			return old.SessionID == s.SessionID && old.StartedAt == s.StartedAt && old.Role == s.Role
		}
		// The ledger is append-only. Use the original index to disambiguate
		// legacy records with missing IDs or repeated session identities.
		if i >= len(j.Sessions) || !same(j.Sessions[i]) {
			m.watch.session = slices.IndexFunc(j.Sessions, same)
		}
	}
	if m.watch.session < 0 || m.watch.session >= len(j.Sessions) {
		m.watch.session = len(j.Sessions) - 1
		m.watch.sessionDetails = false
	}
	m.job = j
}

func (m *Model) historyIndex() int {
	n := len(m.job.Sessions)
	if m.watch.session < 0 || m.watch.session >= n {
		return n - 1
	}
	return m.watch.session
}

func (m *Model) historyKey(key string) bool {
	w := &m.watch
	if w.sessionDetails {
		switch key {
		case "pgup", "pgdown", "up", "down":
		default:
			return false
		}
		width, height := m.dimensions()
		width = max(1, width-4)
		text := historyDetails(m.job.Sessions[m.historyIndex()], m.historyIndex())
		_, room := m.ticketHeader(width, height)
		step := 1
		if key == "pgup" || key == "pgdown" {
			step = room
		}
		if key == "pgup" || key == "up" {
			step = -step
		}
		limit := max(0, lineCount(ansi.Wrap(text, width, " "))-room)
		w.top = min(limit, max(0, min(w.top, limit)+step))
		return true
	}
	if key == "pgup" || key == "pgdown" {
		width, height := m.dimensions()
		width = max(1, width-4)
		_, room := m.ticketHeader(width, height)
		overview, overviewRoom := m.historyOverview(width, room)
		limit := max(0, lineCount(overview)-overviewRoom)
		step := overviewRoom
		if key == "pgup" {
			step = -step
		}
		m.offset = min(limit, max(0, min(m.offset, limit)+step))
		return true
	}
	i := m.historyIndex()
	if i < 0 {
		return false
	}
	switch key {
	case "up":
		w.session = min(len(m.job.Sessions)-1, i+1)
	case "down":
		w.session = max(0, i-1)
	case "enter":
		w.session, w.sessionDetails, w.top = i, true, 0
	default:
		return false
	}
	return true
}

func historyValue(s string) string {
	if s == "" {
		return "—"
	}
	return clean(s)
}

func sessionResult(s pricing.Entry) string {
	switch s.Decision {
	case "done":
		if s.Outcome == "Approved" {
			return s.Outcome
		}
		return "Completed"
	case "changes":
		return "Changes requested"
	case "needs_input":
		return "Needs input"
	}
	switch s.Outcome {
	case "Turn completed":
		return "Completed"
	case "Approved", "Changes requested", "Needs input", "Completed", "Repair routed":
		return s.Outcome
	case "":
		return "—"
	default:
		return "Failed"
	}
}

func sessionDuration(s pricing.Entry) string {
	if s.StartedAt == 0 && s.DurationMS == 0 {
		return "—"
	}
	if s.DurationMS == 0 {
		return "0"
	}
	return (time.Duration(s.DurationMS) * time.Millisecond).String()
}

func historyAmount(currency string, amount float64, estimated bool, precision int) string {
	value := "0"
	if amount > 0 {
		value = fmt.Sprintf("%.*f", precision, amount)
		if strings.Trim(value, "0.") == "" {
			value = fmt.Sprintf("<%.*f", precision, math.Pow10(-precision))
		}
	}
	if currency != "" {
		value = clean(currency) + " " + value
	}
	if estimated {
		value = "≈" + value
	}
	return value
}

func sessionCost(s pricing.Entry, precision int) string {
	if s.Usage.Cost == nil {
		return "—"
	}
	return historyAmount(s.Usage.Currency, *s.Usage.Cost, s.Estimated, precision)
}

func mrURL(j protocol.Job) string {
	raw := j.MRURL
	if raw == "" && (j.Status == "ready to merge" || j.Status == "merged") {
		raw = j.Detail
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return raw
}

func historySummary(j protocol.Job) string {
	status := "—"
	if j.Status != "" {
		status = strings.ToUpper(j.Status[:1]) + clean(j.Status[1:])
	}
	lines := []string{status}
	if j.MR > 0 {
		label := fmt.Sprintf("MR !%d", j.MR)
		if target := mrURL(j); target != "" {
			label = ansi.SetHyperlink(target) + label + ansi.ResetHyperlink()
		}
		lines = append(lines, label)
	}
	repairs := fmt.Sprintf("%d repairs used", j.Rounds)
	if j.RepairLimit != nil {
		repairs = fmt.Sprintf("%d of %d repairs used", j.Rounds, *j.RepairLimit)
	}
	return strings.Join(append(lines, repairs), " · ")
}

func historyUsage(entries []pricing.Entry) string {
	total := pricing.Sum(entries)
	costs := make(map[string]bool, len(total.Amounts))
	for _, entry := range entries {
		if entry.Usage.Cost != nil {
			costs[entry.Usage.Currency] = costs[entry.Usage.Currency] || entry.Estimated
		}
	}
	var amounts []string
	for currency, amount := range total.Amounts {
		amounts = append(amounts, historyAmount(currency, amount, costs[currency], 2))
	}
	slices.Sort(amounts)
	cost := "—"
	if len(amounts) > 0 {
		cost = strings.Join(amounts, " + ")
	}
	count := "sessions"
	if len(entries) == 1 {
		count = "session"
	}
	return fmt.Sprintf("%d %s · %s tokens · %s", len(entries), count, tokenLabel(total, true), cost)
}

func historyDetails(s pricing.Entry, index int) string {
	start := "—"
	if s.StartedAt != 0 {
		start = time.Unix(s.StartedAt, 0).Local().Format(time.RFC3339)
	}
	source := "—"
	if s.Usage.Cost != nil {
		source = "Reported by ACP"
		if s.Estimated {
			source = "Estimated from model rates"
			if s.RateDate != "" {
				source += " (" + clean(s.RateDate) + ")"
			}
		}
	}
	number := func(v *int64) string {
		if v == nil {
			return "—"
		}
		return fmt.Sprint(*v)
	}
	u := s.Usage
	total := pricing.Sum([]pricing.Entry{s})
	tokens := "—"
	if total.TokenSessions != 0 {
		tokens = fmt.Sprint(total.Tokens)
		if total.FromBreakdown {
			tokens = "≈" + tokens
		}
		if total.PartialTokens {
			tokens += "+?"
		}
	}
	result := sessionResult(s)
	if s.RepairTrigger != "" {
		result = "Repair · " + result
	}
	lines := []string{
		fmt.Sprintf("Session #%d · %s · %s", index+1, historyValue(s.Role), result),
		"Session ID  " + historyValue(s.SessionID),
		"Agent  " + historyValue(s.Agent),
		"Model  " + historyValue(s.Model),
		"Started  " + start,
		"Duration  " + sessionDuration(s),
		"Context  " + number(u.Used) + " / " + number(u.Size),
		"Tokens  " + tokens,
	}
	tokenCount := func(count int64, present bool) string {
		if !present {
			return "—"
		}
		return fmt.Sprint(count)
	}
	breakdown := fmt.Sprintf("Input %s · Output %s · Cache read %s · Cache write %s",
		tokenCount(u.Input, u.HasInput || u.HasTokens),
		tokenCount(u.Output, u.HasOutput || u.HasTokens),
		tokenCount(u.CachedInput, u.HasCacheRead || u.CachedInput != 0),
		tokenCount(u.CachedWrite, u.HasCacheWrite || u.CachedWrite != 0))
	if u.Incomplete && (u.HasTokens || u.HasInput || u.HasOutput || u.HasCacheRead || u.HasCacheWrite) {
		breakdown += " (partial)"
	}
	lines = append(lines, breakdown, "Cost  "+sessionCost(s, 4), "Cost source  "+source)
	if s.RepairTrigger != "" {
		lines = append(lines, "", "Repair trigger", clean(s.RepairTrigger))
	}
	if s.Message != "" {
		lines = append(lines, "", clean(s.Message))
	} else if sessionResult(s) == "Failed" {
		lines = append(lines, "", clean(s.Outcome))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) historyTable(width, height int) string {
	j := m.job
	if len(j.Sessions) == 0 {
		return "No saved sessions."
	}
	cols := []table.Column{{Title: "Session", Width: 7}, {Title: "Role", Width: 11}, {Title: "Result", Width: 19}}
	switch {
	case width >= 76:
		cols = append(cols, table.Column{Title: "Duration", Width: 10}, table.Column{Title: "Tokens", Width: 8}, table.Column{Title: "Cost", Width: 15})
	case width >= 59:
		cols = append(cols, table.Column{Title: "Duration", Width: 9}, table.Column{Title: "Tokens", Width: 8})
	case width >= 50:
		cols = append(cols, table.Column{Title: "Duration", Width: 9})
	case width < 40:
		cols[0].Width = min(7, max(1, (width-3)/4))
		cols[1].Width = min(10, max(1, (width-3)/3))
		cols[2].Width = max(1, width-3-cols[0].Width-cols[1].Width)
	}
	visible := max(1, height-1)
	cursor := len(j.Sessions) - 1 - m.historyIndex()
	// SetCursor does not scroll the Bubbles viewport. Give it a window
	// containing the selected row, with context above it when space allows.
	first := max(0, cursor-visible+1)
	end := min(first+visible, len(j.Sessions))
	data := make([]table.Row, 0, end-first)
	for row := first; row < end; row++ {
		i := len(j.Sessions) - 1 - row
		s := j.Sessions[i]
		result := sessionResult(s)
		if s.RepairTrigger != "" {
			result = "Repair · " + result
		}
		role := strings.Join(strings.Fields(historyValue(s.Role)), " ")
		data = append(data, table.Row{fmt.Sprintf("#%d", i+1), role, result, sessionDuration(s),
			tokenLabel(pricing.Sum([]pricing.Entry{s}), true), sessionCost(s, 2)}[:len(cols)])
	}
	styles := table.Styles{
		Header:   m.theme.highlight().PaddingRight(1),
		Cell:     lg.NewStyle().PaddingRight(1),
		Selected: lg.NewStyle().Foreground(m.theme.footerText).Background(m.theme.footerBackground).Bold(true),
	}
	t := table.New(table.WithStyles(styles), table.WithColumns(cols), table.WithRows(data), table.WithWidth(width))
	t.SetHeight(max(2, height))
	t.SetCursor(cursor - first)
	return t.View()
}

func (m *Model) historyOverview(width, height int) (string, int) {
	j := m.job
	overview := historyUsage(j.Sessions)
	priced := len(j.Sessions) - pricing.Sum(j.Sessions).Unpriced
	if priced < len(j.Sessions) {
		overview += fmt.Sprintf("\nCost available for %d of %d sessions", priced, len(j.Sessions))
	}
	if j.Detail != "" && j.Detail != mrURL(j) {
		detail := j.Detail
		if j.MR > 0 {
			prefix := fmt.Sprintf("MR !%d pipeline ", j.MR)
			if suffix, ok := strings.CutPrefix(detail, prefix); ok {
				detail = "Merge request pipeline " + suffix
			}
		}
		overview += "\n" + clean(detail)
	}
	tableRoom := 2
	if len(j.Sessions) == 0 {
		tableRoom = 1
	}
	return ansi.Wrap(overview, width, " "), max(1, height-tableRoom)
}

func (m *Model) historyBody(width, height int) string {
	if m.watch.sessionDetails {
		i := m.historyIndex()
		return rows(historyDetails(m.job.Sessions[i], i), width, height, m.watch.top, false)
	}
	overview, room := m.historyOverview(width, height)
	visible := rows(overview, width, room, m.offset, false)
	return visible + "\n" + m.historyTable(width, height-lineCount(visible))
}
