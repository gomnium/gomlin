package tui

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/protocol"
)

// Align two labels to the edges of a single terminal row. Prefer the right
// label when the row is too narrow for both.
func ends(left, right string, width int) string {
	right = fit(right, width)
	left = fit(left, max(0, width-lg.Width(right)-1))
	return left + strings.Repeat(" ", max(0, width-lg.Width(left)-lg.Width(right))) + right
}

func (m *Model) dashboard() (string, image.Rectangle) {
	w, h := max(1, m.w), max(1, m.h)
	inner := max(1, w-2)
	t := m.theme
	muted := lg.NewStyle().Foreground(t.muted)
	api := muted.Render("○ API offline")
	if m.ready {
		api = lg.NewStyle().Foreground(t.success).Render("●") + " API online"
	}
	header := ends(t.highlight().Render("GOMLIN"), api, inner)
	var tabs []string
	for i, name := range []string{"Overview", "Live jobs", "History"} {
		style := muted
		if i == m.tab {
			style = lg.NewStyle().Foreground(t.footerText).Background(t.accent).Bold(true)
		}
		if w < 34 && i != m.tab {
			name = ""
		}
		label := strings.TrimSpace(fmt.Sprintf("%d %s", i+1, name))
		tabs = append(tabs, style.Render(" "+label+" "))
	}

	metrics := fmt.Sprintf("Tickets %d/%d   Runners %d/%d   Workers %d", m.status.Active, m.status.MaxTickets, m.status.ReservedRunners, m.status.MaxRunners, m.status.Workers)
	if inner < 41 {
		metrics = fmt.Sprintf("%d/%d tickets · %d/%d runners · %d live", m.status.Active, m.status.MaxTickets, m.status.ReservedRunners, m.status.MaxRunners, m.status.Workers)
	}
	lines := []string{header, strings.Join(tabs, " "), "", fit(metrics, inner), muted.Render(strings.Repeat("─", inner))}
	jobs := m.jobs()
	if len(jobs) == 0 {
		empty := []string{"No active tickets.", "No live ticket sessions reported.", "No tickets in History yet."}
		lines = append(lines, muted.Render(empty[m.tab]))
	} else {
		const referenceHeader = "Issue / MR"
		referenceWidth := len(referenceHeader) + 1
		for _, j := range jobs {
			width := len(fmt.Sprintf("#%d", j.Issue))
			if j.MR > 0 {
				width += lg.Width(referenceSeparator) + len(fmt.Sprintf("!%d", j.MR))
			}
			referenceWidth = max(referenceWidth, width+1)
		}
		referenceWidth = min(referenceWidth, max(0, inner-2))
		projectWidth := min(26, inner/5)
		stageWidth := 0
		if inner >= 76 {
			stageWidth = min(15, inner/7)
		}
		statusWidth := min(16, inner/5)
		for _, j := range jobs {
			statusWidth = max(statusWidth, min(len(ticketStatus(j.Status))+1, inner/4))
		}
		titleSpace := inner - 2 - projectWidth - statusWidth - stageWidth - 8
		const minTitleWidth = 8
		const usageWidth = 23
		wideUsage := inner >= 92+referenceWidth-(len(referenceHeader)+1) &&
			titleSpace >= referenceWidth+minTitleWidth+usageWidth
		if wideUsage {
			titleSpace -= usageWidth
		}
		if inner >= 58 {
			referenceWidth = min(referenceWidth, max(len(referenceHeader)+1, titleSpace-minTitleWidth))
		}
		row := func(marker, project, id, title, status, stage, repairs, tokens, cost string) string {
			col := func(value string, width int) string {
				if width <= 0 {
					return ""
				}
				text := ansi.Truncate(value, width-1, "…")
				return text + strings.Repeat(" ", max(0, width-lg.Width(text)))
			}
			reference := id + strings.Repeat(" ", max(0, referenceWidth-lg.Width(id)))
			if inner < 58 {
				projectWidth := min(14, inner/4, max(0, inner-2-referenceWidth-8))
				return fit(marker+" "+reference+col(project, projectWidth)+col(repairs, 8)+col(status, statusWidth)+title, inner)
			}
			titleWidth := titleSpace - referenceWidth
			s := marker + " " + col(project, projectWidth) + reference + col(title, titleWidth) + col(status, statusWidth)
			if stageWidth > 0 {
				s += col(stage, stageWidth)
			}
			s += col(repairs, 8)
			if wideUsage {
				s += col(tokens, 10) + cost
			}
			return fit(s, inner)
		}
		if !wideUsage {
			tokens, cost := ticketUsageLabels(jobs[min(max(0, m.row), len(jobs)-1)], false)
			lines = append(lines, fit("Selected · Tokens "+tokens+" · Cost "+cost, inner))
		}
		lines = append(lines, muted.Render(row(" ", "Project", ansi.Truncate(referenceHeader, max(0, referenceWidth-1), "…"), "Title", "Status", "Stage", "Repairs", "Tokens", "Cost")))
		avail := max(1, h-len(lines)-1)
		start := max(0, min(m.row, len(jobs)-1)-avail+1)
		for i := start; i < min(len(jobs), start+avail); i++ {
			j := jobs[i]
			marker, title := " ", clean(j.Title)
			if i == m.row {
				marker, title = t.highlight().Render("›"), t.highlight().Render(title)
			}
			tokens, cost := ticketUsageLabels(j, false)
			lines = append(lines, row(marker, projectLabel(j), dashboardReferences(j, max(0, referenceWidth-1)), title,
				lg.NewStyle().Foreground(t.statusColor(j.Status)).Render(ticketStatus(j.Status)), clean(j.Stage), repairCount(j), tokens, cost))
		}
	}
	out := make([]string, 0, h)
	for i := 0; i < h-1; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, " "+fit(line, inner))
	}
	footer, attentionWidth := m.dashboardFooter(w)
	return strings.Join(append(out, footer), "\n"), image.Rect(0, h-1, attentionWidth, h)
}

const referenceSeparator = " · "

func dashboardReferences(j protocol.Job, width int) string {
	issue := fmt.Sprintf("#%d", j.Issue)
	if len(issue) > width {
		return ansi.Truncate(issue, width, "…")
	}
	text := terminalLink(j.IssueURL, issue)
	if j.MR > 0 {
		mr := fmt.Sprintf("!%d", j.MR)
		remaining := width - len(issue) - lg.Width(referenceSeparator)
		if len(mr) <= remaining {
			text += referenceSeparator + terminalLink(j.MRURL, mr)
		} else if remaining > 0 {
			text += referenceSeparator + ansi.Truncate(mr, remaining, "…")
		} else if width > len(issue) {
			text += "…"
		}
	}
	return text
}

func (m *Model) dashboardFooter(w int) (string, int) {
	build := m.build.Label()
	if build == "" {
		build = buildinfo.Current().Label()
	}
	width := max(0, w-2)
	style := lg.NewStyle().Foreground(m.theme.footerText).Background(m.theme.footerBackground).Bold(true)
	message := m.status.Error
	if m.overviewErr != "" {
		message = m.overviewErr
	}
	if m.page == "" && m.err != "" {
		message = m.err
	}
	if message != "" {
		return fit(style.Background(m.theme.warning).Render(" "+ends(clean(message), build, width)+" "), w), 0
	}

	n := 0
	for _, job := range m.status.Jobs {
		if job.NeedsAttention() {
			n++
		}
	}
	if n == 0 {
		hints := createKey + " Create · " + helpKey + " Help · " + quitKey + " Quit"
		return fit(style.Render(" "+ends(hints, build, width)+" "), w), 0
	}

	count := fmt.Sprintf("%d need attention", n)
	hints := count + fmt.Sprintf(" · %s Open · %d workers", attentionKey, m.status.Workers)
	row := hints
	if len(count)+lg.Width(build)+1 <= width {
		row = ends(hints, build, width)
	}
	footer := style.Background(m.theme.warning).Render(" "+count) + style.Render(row[len(count):]+" ")
	return fit(footer, w), min(w, 1+len(count))
}

func ticketStatus(status string) string {
	switch status {
	case "ready to merge":
		return "Ready to merge"
	case protocol.IssueUnavailable:
		return "Issue unavailable"
	case "merge request unavailable":
		return "MR unavailable"
	case "closed":
		return "Closed"
	case "merged":
		return "Merged"
	}
	return clean(status)
}

func (t Theme) statusColor(status string) color.Color {
	switch status {
	case "merged", "ready to merge":
		return t.success
	case "needs input", "login required", "queued", "waiting":
		return t.warning
	case "blocked", "failed":
		return t.failure
	}
	return t.primary
}
