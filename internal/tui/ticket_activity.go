package tui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/activity"
	"github.com/gomnium/gomlin/internal/protocol"
)

type ticketWatch struct {
	generation                int
	pending, history, details bool
	sessionDetails, showURL   bool
	session, urlTop           int
	selected                  string
	snapshot                  activity.Snapshot
	// Frozen text belongs to the operator's current reading position.
	frozen  string
	top     int
	err     string
	started int64
}

type activityResult struct {
	generation, job int
	started         int64
	data            activity.Snapshot
	err             error
}

func (m *Model) openDetails(j protocol.Job) tea.Cmd {
	m.job, m.page, m.offset = j, "details", 0
	m.watch = ticketWatch{generation: m.watch.generation + 1, history: j.Live == nil, session: len(j.Sessions) - 1}
	return m.pollActivity()
}

func (m *Model) pollActivity() tea.Cmd {
	if m.page != "details" || m.watch.history || m.job.Live == nil || m.api == nil {
		return nil
	}
	w := &m.watch
	started := m.job.Live.StartedAt
	if w.started != started {
		w.generation++
		w.started, w.pending = started, false
		w.snapshot, w.selected, w.err = activity.Snapshot{}, "", ""
		w.details, w.frozen, w.top = false, "", 0
	}
	if w.pending {
		return nil
	}
	w.pending = true
	gen, id := w.generation, m.job.ID
	return func() tea.Msg {
		result := activityResult{job: id, generation: gen, started: started}
		result.err = m.api.JSON(m.ctx, "GET", fmt.Sprintf("jobs/%d/activity", id), nil, &result.data)
		return result
	}
}

func (m *Model) updateActivity(x activityResult) {
	w := &m.watch
	if m.page != "details" || x.job != m.job.ID || x.generation != w.generation {
		return
	}
	w.pending = false
	if m.job.Live == nil || m.job.Live.StartedAt != x.started {
		return
	}
	if x.err != nil {
		w.err = clean(x.err.Error())
		return
	}
	w.err = ""
	w.snapshot = x.data
	if len(w.snapshot.Agents) == 0 {
		w.selected = ""
		w.details = false
		w.frozen = ""
		return
	}
	if slices.IndexFunc(w.snapshot.Agents, func(a activity.Agent) bool { return a.ID == w.selected }) < 0 {
		w.selected = w.snapshot.Agents[0].ID
		w.details = false
		w.frozen = ""
	}
}

// Keep siblings in announcement order. Selection follows the ACP session ID
// when another branch of the tree gains a child.
type agentRow struct {
	agent activity.Agent
	depth int
}

func agentRows(s activity.Snapshot) []agentRow {
	var rows []agentRow
	seen := make(map[string]bool)
	var visit func(string, int)
	visit = func(parent string, depth int) {
		for _, a := range s.Agents {
			if a.Parent != parent || a.ID == "" || seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			rows = append(rows, agentRow{a, depth})
			visit(a.ID, depth+1)
		}
	}
	visit("", 0)
	return rows
}
func selectedRow(rows []agentRow, id string) int {
	return max(0, slices.IndexFunc(rows, func(r agentRow) bool { return r.agent.ID == id }))
}
func (m *Model) watchKey(key string) bool {
	w := &m.watch
	switch key {
	case "left", "right":
		w.showURL = false
		if w.history != (key == "right") {
			w.history = key == "right"
			w.details, w.sessionDetails, w.frozen, w.top, m.offset = false, false, "", 0, 0
		}
		return true
	case "u", "U":
		if m.job.MR == 0 {
			return false
		}
		w.showURL = !w.showURL
		w.urlTop = 0
		return true
	case "esc":
		if w.showURL {
			w.showURL = false
			return true
		}
		if w.sessionDetails {
			w.sessionDetails, w.top = false, 0
			return true
		}
		if !w.details {
			return false
		}
		w.details, w.frozen, w.top = false, "", 0
		return true
	}
	if w.showURL {
		switch key {
		case "enter":
			return true
		case "pgup", "pgdown", "up", "down":
			width, height := m.dimensions()
			text, room := m.ticketURLPage(width, height)
			step := 1
			if key == "pgup" || key == "pgdown" {
				step = room
			}
			if key == "pgup" || key == "up" {
				step = -step
			}
			limit := max(0, lineCount(text)-room)
			w.urlTop = min(limit, max(0, min(w.urlTop, limit)+step))
			return true
		}
	}
	if w.history {
		return m.historyKey(key)
	}
	if m.job.Live == nil && !w.details {
		return false
	}
	rs := agentRows(w.snapshot)
	if len(rs) == 0 {
		return false
	}
	i := selectedRow(rs, w.selected)
	if !w.details {
		switch key {
		case "up", "k":
			i = max(0, i-1)
		case "down", "j":
			i = min(len(rs)-1, i+1)
		case "enter":
			w.details = true
		default:
			return false
		}
		w.selected = rs[i].agent.ID
		return true
	}
	switch key {
	case "f", "F":
		w.frozen, w.top = "", 0
	case "pgup", "pgdown", "up", "down", "k", "j":
		width, height := m.dimensions()
		width = max(1, width-4)
		_, right := agentPaneWidths(width)
		_, room := m.ticketHeader(width, height)
		_, contentHeight := m.liveActivityLayout(rs[i].agent, width, room)
		height = agentOutputHeight(contentHeight)
		if w.frozen == "" {
			w.frozen = m.agentText(rs[i].agent, right)
			w.top = max(0, lineCount(w.frozen)-height)
		}
		delta := 1
		if key == "pgup" || key == "pgdown" {
			delta = max(1, height-1)
		}
		if key == "pgup" || key == "up" || key == "k" {
			delta = -delta
		}
		w.top = min(max(0, lineCount(w.frozen)-height), max(0, w.top+delta))
	default:
		return false
	}
	return true
}

func lineCount(s string) int { return strings.Count(s, "\n") + 1 }
func clock(at int64) string  { return time.Unix(at, 0).Local().Format("15:04:05") }

func (m *Model) agentText(a activity.Agent, width int) string {
	var out []string
	heading := m.theme.highlight().Render
	if len(a.Events) > 0 {
		out = append(out, heading("Recent activity"))
		for _, ev := range a.Events {
			out = append(out, clock(ev.At)+"  "+clean(ev.Label))
		}
		out = append(out, "")
	}
	if a.Message != "" {
		out = append(out, heading("Latest message")+"  "+clock(a.MessageAt), m.markdown(-2, a.Message, width), "")
	}
	for _, tool := range a.Tools {
		out = append(out, heading(clean(tool.Title))+"  "+clean(tool.Status))
		if tool.Output != "" {
			out = append(out, clean(tool.Output))
		} else {
			out = append(out, "No output reported")
		}
		out = append(out, "")
	}
	if len(out) == 0 {
		return "Waiting for agent output…"
	}
	return ansi.Wrap(strings.TrimRight(strings.Join(out, "\n"), "\n"), width, " ")
}

func (m *Model) agentSummary(a activity.Agent, width, height int) string {
	head := m.theme.highlight().Render
	lines := []string{head(clean(a.Title))}
	if a.Parent != "" {
		for _, p := range m.watch.snapshot.Agents {
			if p.ID == a.Parent {
				lines = append(lines, "Subagent of "+clean(p.Title))
				break
			}
		}
	}
	state := strings.ReplaceAll(clean(a.State), "_", " ")
	if a.State == "running" && m.ready && m.watch.err == "" {
		state = m.spin.View() + " " + state
	}
	lines = append(lines, state)
	if n := len(a.Tools); n > 0 {
		t := a.Tools[n-1]
		lines = append(lines, fit(clean(t.Title)+"  "+clean(t.Status), width))
	}
	if a.Message != "" {
		lines = append(lines, "", head("Latest message"))
		lines = append(lines, rows(clean(a.Message), width, 2, 0, true))
	}
	if n := len(a.Tools); n > 0 && a.Tools[n-1].Output != "" {
		lines = append(lines, "", head("Latest output"), rows(clean(strings.TrimRight(a.Tools[n-1].Output, "\n")), width, 2, 0, true))
	}
	if len(a.Events) > 0 && height-lineCount(strings.Join(lines, "\n")) > 2 {
		lines = append(lines, "", head("Recent activity"))
		room := max(1, height-lineCount(strings.Join(lines, "\n")))
		for _, e := range a.Events[max(0, len(a.Events)-room):] {
			lines = append(lines, fit(clock(e.At)+"  "+clean(e.Label), width))
		}
	}
	return rows(strings.Join(lines, "\n"), width, height, 0, false)
}

func (m *Model) ticketHeader(width, height int) (string, int) {
	j := m.job
	head := m.theme.highlight().Render
	live, history := "← Live activity", "→ History"
	if m.watch.history {
		history = head(history)
	} else {
		live = head(live)
	}
	summary := rows(historySummary(j), width, 3, 0, false)
	header := strings.Join([]string{fit(head(clean(j.Title)), width), fit(live+"    "+history, width), strings.Repeat("─", width), summary}, "\n")
	room := max(1, height-5-lineCount(summary))
	return header + "\n", room
}

func (m *Model) ticketURLPage(width, height int) (string, int) {
	return ansi.Wrap(historyValue(mrURL(m.job)), max(1, width-4), " "), max(1, height-2)
}

func (m *Model) watchPanel(w, h int) (title, body, footer string) {
	j, watch := m.job, &m.watch
	width := max(1, w-4)
	title = fmt.Sprintf("Ticket #%d · %s", j.Issue, projectLabel(j))
	if watch.showURL {
		text, room := m.ticketURLPage(w, h)
		return title, rows(text, width, room, watch.urlTop, false), "PgUp/PgDn scroll · U/Esc back"
	}
	head := m.theme.highlight().Render
	header, height := m.ticketHeader(width, h)
	actions := ""
	switch j.Status {
	case "ready to merge", "blocked":
		actions = "R Request changes · "
	case "needs input":
		actions = "E Answer · "
	}
	if j.CanRetryReview {
		actions = retryReviewKey + " Retry review · " + actions
	}
	if j.MR > 0 {
		actions = "U URL · " + actions
	}
	tabs := "← Live · → History"
	footer = actions + tabs + " · Esc close"
	if watch.history {
		footer = actions + tabs + " · ↑↓ Select · Enter Details · Esc close"
		if len(j.Sessions) == 0 {
			footer = actions + tabs + " · Esc close"
		}
		if watch.sessionDetails {
			footer = actions + "PgUp/PgDn scroll · Esc Back"
		}
		return title, header + m.historyBody(width, height), footer
	}
	if j.Live == nil && !watch.details {
		text := clean(j.Detail)
		if j.Detail == mrURL(j) {
			text = ""
		}
		if text == "" {
			text = "No active agent session"
		}
		if j.Status == "blocked" {
			text = head("Last blocker") + "\n" + text
		}
		left, right := agentPaneWidths(width)
		label := "No active session"
		if n := len(j.Sessions); n > 0 {
			label = fmt.Sprintf("Last session #%d", n)
			if id := shortSessionID(j.Sessions[n-1].SessionID); id != "" {
				label += "\n" + id
			}
		}
		main := rows(text, right, height, m.offset, false)
		if left > 0 {
			label = lg.NewStyle().Width(left).Render(rows(label+"\n0 agents running", left, height, 0, false))
			border := strings.TrimSuffix(strings.Repeat(" │ \n", height), "\n")
			main = lg.JoinHorizontal(lg.Top, label, border, main)
		}
		return title, header + main, footer
	}
	if !m.ready || watch.err != "" {
		msg := "API offline · displaying last received activity"
		if m.ready {
			msg = "Activity unavailable · " + watch.err
		}
		header += fit(msg, width) + "\n"
	}
	rs := agentRows(watch.snapshot)
	haveFeed := len(rs) > 0
	if !haveFeed {
		name := j.Stage
		if j.Live != nil {
			name = j.Live.Role
		}
		rs = []agentRow{{agent: activity.Agent{Title: name, State: "running"}}}
	}
	i := selectedRow(rs, watch.selected)
	a := rs[i].agent
	left, right := agentPaneWidths(width)
	gauge, contentHeight := m.liveActivityLayout(a, width, height)
	sessionNumber := len(j.Sessions)
	if j.Live != nil {
		sessionNumber++
	}
	roster := m.agentRoster(rs, i, left, contentHeight, sessionNumber, watch.snapshot.Limited)
	var main string
	switch {
	case watch.details && haveFeed:
		mode := "Following"
		if j.Live == nil {
			mode = "Turn ended"
		}
		if watch.frozen != "" {
			mode = "Paused"
		}
		text := watch.frozen
		if text == "" {
			text = m.agentText(a, right)
		}
		room := agentOutputHeight(contentHeight)
		top := watch.top
		if watch.frozen == "" {
			top = max(0, lineCount(text)-room)
		}
		main = fit(head(clean(a.Title))+" · "+mode, right) + "\n" + fit("ACP ID "+clean(a.ID), right) + "\n" + rows(text, right, room, top, false)
		main = rows(main, right, contentHeight, 0, false)
		footer = actions + "PgUp/PgDn scroll · F Follow · Esc Back"
	case haveFeed:
		main = m.agentSummary(a, right, contentHeight)
		footer = actions + tabs + " · Enter Details · Esc close"
		if len(rs) > 1 {
			footer = actions + tabs + " · ↑↓ Agent · Enter Details · Esc close"
		}
	default:
		main = "Waiting for agent activity…"
		if j.Live != nil && j.Live.Activity != "" {
			main = clean(j.Live.Activity)
		}
		main = rows(main, right, contentHeight, 0, false)
	}
	pane := main
	if left > 0 {
		border := strings.TrimSuffix(strings.Repeat(" │ \n", contentHeight), "\n")
		pane = lg.JoinHorizontal(lg.Top, roster, border, main)
	}
	padding := max(0, contentHeight-lineCount(pane))
	return title, header + pane + strings.Repeat("\n", padding) + "\n" + gauge, footer
}

func (m *Model) liveActivityLayout(a activity.Agent, width, room int) (gauge string, contentHeight int) {
	gauge = m.theme.liveContextGauge(a.Context, m.watch.snapshot.ContextWarningTokens, width)
	contentHeight = room - lineCount(gauge)
	if !m.ready || m.watch.err != "" {
		contentHeight--
	}
	return gauge, max(1, contentHeight)
}

func agentOutputHeight(contentHeight int) int {
	return max(1, contentHeight-2) // Agent title and ACP ID.
}

func (t Theme) liveContextGauge(reading *activity.Context, threshold, width int) string {
	if reading == nil || reading.Used < 0 || reading.Size <= 0 {
		return ansi.Wrap("Context unavailable", width, " ")
	}

	fraction := float64(reading.Used) / float64(reading.Size)
	percentage := math.Round(float64(reading.Used) * 100 / float64(reading.Size))
	percent := fmt.Sprintf("%.0f%%", percentage)
	counts := contextTokens(reading.Used) + " / " + contextTokens(reading.Size)
	fill, zone := t.primary, ""
	if threshold > 0 {
		limit := int64(threshold)
		switch {
		case reading.Used > limit:
			fill, zone = t.failure, "Over threshold"
		case reading.Used >= limit-limit/5: // First integer at or above 80%.
			fill, zone = t.warning, "Near threshold"
		default:
			fill, zone = t.success, "Smart zone"
		}
	}

	const (
		contextLabel = "Context"
		minBarWidth  = 5
		maxBarWidth  = 24
	)
	readout := []string{percent, counts}
	if zone != "" {
		readout = append(readout, zone)
	}
	usage := strings.Join(readout, " · ")
	barWidth := min(maxBarWidth, width-ansi.StringWidth(contextLabel+"  "+usage))
	inline := barWidth >= minBarWidth
	if !inline {
		barWidth = min(maxBarWidth, width)
	}

	bar := progress.New(
		progress.WithWidth(barWidth),
		progress.WithoutPercentage(),
		progress.WithFillCharacters('━', '━'),
		progress.WithColors(fill),
	)
	bar.EmptyColor = lg.Color("#606970")
	rendered := bar.ViewAs(min(1, fraction))
	if inline {
		return contextLabel + " " + rendered + " " + usage
	}
	return ansi.Wrap(contextLabel+"\n"+rendered+"\n"+strings.Join(readout, "\n"), width, " ")
}

func contextTokens(tokens int64) string {
	if tokens < 1000 {
		return strconv.FormatInt(tokens, 10)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1000), ".0") + "K"
}

// Geometry depends only on the terminal. Starting or finishing a child cannot
// move the output column. At widths below four cells even a divider cannot fit.
func agentPaneWidths(width int) (int, int) {
	if width < 5 {
		return 0, max(1, width)
	}
	left := min(32, max(1, width/3))
	return left, max(1, width-left-3)
}

func shortSessionID(id string) string {
	id = strings.Join(strings.Fields(clean(id)), " ")
	r := []rune(id)
	if len(r) <= 8 {
		return id
	}
	return "…" + string(r[len(r)-7:])
}

func (m *Model) agentRoster(rs []agentRow, selected, width, height, session int, limited bool) string {
	if width == 0 {
		return ""
	}
	head := m.theme.highlight().Render
	active := 0
	for _, r := range rs {
		if r.depth > 0 && r.agent.State == "running" {
			active++
		}
	}
	count := fmt.Sprintf("%d/%d", active, len(rs)-1)
	if limited {
		count += "+"
	}
	lines := []string{fit(head(fmt.Sprintf("Session #%d", session)), width), fit(count+" subagents running", width)}
	step := 1
	if height >= 7 {
		step = 2
	}
	capacity := max(1, (height-len(lines))/step)
	first := max(0, selected-capacity+1)
	for index := first; index < min(len(rs), first+capacity); index++ {
		r := rs[index]
		indent := strings.Repeat(" ", min(r.depth, 3))
		marker := "  "
		if index == selected {
			marker = "▸ "
		}
		check := ""
		if r.agent.State == "finished" {
			check = "✓ "
		}
		entry := marker + indent + check + clean(r.agent.Title)
		id := shortSessionID(r.agent.ID)
		if step == 1 && id != "" {
			entry += " " + id
		}
		entry = fit(entry, width)
		if index == selected {
			entry = head(entry)
		}
		lines = append(lines, entry)
		if step == 2 {
			line := strings.ReplaceAll(clean(r.agent.State), "_", " ")
			if id != "" {
				line = id + " · " + line
			}
			lines = append(lines, fit("  "+indent+line, width))
		}
	}
	return lg.NewStyle().Width(width).Render(strings.Join(lines[:min(len(lines), height)], "\n"))
}
