package tui

import (
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
	"image"
	"image/color"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func fit(s string, w int) string { return ansi.Truncate(s, max(w, 0), "") }
func (t Theme) bandColor(warning bool) color.Color {
	c := t.footerBackground
	if warning {
		c = t.warning
	}
	return c
}
func (t Theme) band(text string, w int, warning bool) string {
	style := lg.NewStyle().Foreground(t.footerText).Background(t.bandColor(warning)).Bold(true)
	if w >= 3 && strings.HasPrefix(text, "● ") {
		return style.Render(" ") + style.Foreground(t.success).Render("●") + style.Width(max(1, w-2)).Render(fit(text[len("●"):], w-2))
	}
	return style.Width(w).Render(fit(" "+text, w))
}
func rows(s string, w, h, offset int, fromEnd bool) string {
	lines := strings.Split(ansi.Wrap(s, max(w, 1), " "), "\n")
	offset = min(max(0, offset), max(0, len(lines)-h))
	if fromEnd {
		offset = max(0, len(lines)-h-offset)
	}
	end := min(len(lines), offset+h)
	if end <= offset {
		return ""
	}
	return strings.Join(lines[offset:end], "\n")
}

// The footer closes the frame. Its end caps fill the inward halves of the
// border cells, meeting the vertical strokes at their centerlines.
func (t Theme) dialog(title, body, footer, hint string, w, h int, warn bool) string {
	w, h = max(1, w), max(1, h)
	edge := lg.NewStyle().Foreground(t.accent)
	if w == 1 {
		return edge.Render(strings.Repeat("│\n", h-1) + "│")
	}
	inside := w - 2
	rule := strings.Repeat("─", inside)
	top := edge.Render("╭" + rule + "╮")
	if inside >= 5 && title != "" {
		label := ansi.Truncate(strings.Join(strings.Fields(clean(title)), " "), inside-4, "…")
		top = edge.Render("╭─ ") + t.highlight().Render(label) + edge.Render(" "+strings.Repeat("─", inside-3-lg.Width(label))+"╮")
	}
	if h == 1 {
		return top
	}
	side := edge.Render("│")
	out := []string{top}
	padding := min(1, inside/2)
	contentWidth := inside - 2*padding
	footerLines := strings.SplitN(footer, "\n", 2)
	if len(footerLines) > h-1 {
		footerLines = footerLines[len(footerLines)-1:]
	}
	bodyHeight := h - 1 - len(footerLines)
	lines := strings.Split(rows(body, max(1, contentWidth), bodyHeight, 0, false), "\n")
	for row := 0; row < bodyHeight; row++ {
		text := ""
		if row < len(lines) {
			text = fit(lines[row], contentWidth)
		}
		out = append(out, side+strings.Repeat(" ", padding)+text+strings.Repeat(" ", inside-padding-lg.Width(text))+side)
	}
	capStyle := lg.NewStyle().Foreground(t.bandColor(warn))
	leftCap, rightCap := capStyle.Render("▐"), capStyle.Render("▌")
	for i, line := range footerLines {
		rowHint := ""
		if i == len(footerLines)-1 {
			rowHint = hint
		}
		line = strings.ReplaceAll(line, "\n", " ")
		out = append(out, leftCap+t.footerRow(line, rowHint, inside, warn)+rightCap)
	}
	return strings.Join(out, "\n")
}

func (t Theme) footerRow(footer, hint string, inside int, warn bool) string {
	bar := ""
	if inside > 0 {
		// Keep the Help key visible even when connection details fill the band.
		hint = fit(hint, max(0, inside-2))
		gap := 0
		if hint != "" && lg.Width(hint)+2 < inside {
			gap = 1
		}
		width := inside - lg.Width(hint) - gap
		if width > 0 {
			bar = t.band(footer, width, warn)
		}
		if hint != "" {
			bar += lg.NewStyle().Foreground(t.footerText).Background(t.bandColor(warn)).Bold(true).Render(hint + strings.Repeat(" ", gap))
		}
	}
	return bar
}

func (m *Model) splashFooter() string {
	// Spinner messages keep the splash rendering even after a connection error.
	clock := time.Now().Format("15:04")
	if m.w < len(clock) {
		return ""
	}
	left := (m.w - len(clock)) / 2
	row := strings.Repeat(" ", left) + clock
	version := buildinfo.Current().Label()
	badgeWidth := lg.Width(version) + 2
	if gap := m.w - len(row) - badgeWidth; gap >= 0 {
		row += strings.Repeat(" ", gap) + m.theme.band(version, badgeWidth, m.err != "")
	}
	return row
}

func (m *Model) View() tea.View {
	var screen string
	var attention image.Rectangle
	var boxes []string
	if m.page == "splash" {
		status := "Connecting to Gomlin server…"
		if m.build.Version != "" {
			status = "Loading tickets and workers…"
		}
		if m.ready {
			status = "Dashboard ready"
		}
		if !m.ready {
			status = m.spin.View() + " " + status
		}
		if m.err != "" {
			status = strings.Join(strings.Fields(clean(m.err)), " ") + " · r retry · q close"
		}
		if m.err != "" {
			status = lg.NewStyle().Foreground(m.theme.warning).Render(status)
		}
		screen = m.splashFooter()
		if m.h > 1 {
			bodyHeight := m.h - 1
			body := fit(status, m.w)
			if bodyHeight == 2 {
				body = lg.JoinVertical(lg.Center, m.theme.splashLogo(m.w, 1), body)
			} else if bodyHeight >= 3 {
				logo := m.theme.splashLogo(m.w, bodyHeight-2)
				divider := m.theme.highlight().Render(strings.Repeat("─", min(24, max(0, m.w))))
				body = lg.JoinVertical(lg.Center, logo, divider, body)
			}
			screen = lg.Place(m.w, bodyHeight, lg.Center, lg.Center, body) + "\n" + screen
		}
	} else {
		screen, attention = m.dashboard()
		if m.page == "arcade" {
			boxes = append(boxes, m.arcadeView())
		} else if m.page != "" {
			w, h := m.dimensions()
			title, body, footer, warning := m.panel(w, h)
			if m.err != "" {
				footer = strings.Join(strings.Fields(clean(m.err)), " ")
				warning = true
			}
			box := m.theme.dialog(title, body, footer, m.helpHint(), w, h, warning)
			boxes = append(boxes, box)
		}
	}
	if m.confirm != nil {
		boxes = append(boxes, m.confirmationView())
	}
	if m.helpOpen {
		boxes = append(boxes, m.helpView())
	}
	v := tea.NewView(m.theme.screen(screen, boxes, attention, m.w, m.h))
	v.AltScreen = true
	return v
}
func (m *Model) panel(w, h int) (title, body, footer string, warn bool) {
	footer = "Esc close"
	title = "Create a ticket"
	if m.project.title != "" && m.page != "projects" {
		if (m.page == "edit" || m.page == "preview" || m.page == "draft-read") && m.session.Draft > 0 {
			title = fmt.Sprintf("Draft #%d", m.session.Draft)
		}
		title += " · " + clean(m.project.title)
	}
	switch m.page {
	case "projects", "drafts", "attention":
		label := "Choose a project"
		if m.page == "drafts" {
			label = "Choose a draft or start a new ticket"
		}
		if m.page == "attention" {
			title = "Needs input"
			label = "Choose a ticket"
		}
		if m.working {
			body = lg.Place(max(1, w-4), max(1, h-4), lg.Center, lg.Center, m.spin.View()+" Loading…")
		} else {
			body = label + "\n\n" + m.picker.View()
		}
		footer = "↑/↓ select · / filter · Enter open · Esc close"
		if m.page == "drafts" {
			footer = "Esc projects · Enter open"
			if _, ok := m.closableDraft(); ok {
				footer += " · " + keyLabel(closeDraftKey) + " close draft"
			}
			footer += " · / filter"
		}
		if m.picker.SettingFilter() {
			footer = "Enter apply · Esc clear"
		} else if m.picker.IsFiltered() {
			footer = strings.Replace(footer, "Esc projects", "Esc clear", 1)
			footer = strings.Replace(footer, "Esc close", "Esc clear", 1)
		}
	case "opening":
		body = m.spin.View() + " Opening planner…"
		footer = "Esc back to drafts"
	case "answer":
		title = fmt.Sprintf("Ticket #%d · %s", m.job.Issue, m.action)
		body = rows(clean(m.job.Detail), w-4, max(2, h/2-3), 0, false) + "\n\n" + m.input.View()
		footer = keyLabel(sendKey) + " send · Enter newline · Esc back"
	case "draft-read":
		body = rows(m.markdown(-1, m.input.Value(), w-4), w-4, h-3, m.offset, false)
		footer = "PgUp/PgDn read · Esc edit"
	case "edit", "preview":
		s := m.session
		separator := " · "
		if m.splitPlannerFooter(w) {
			separator = "\n"
		}
		status := "ACP offline"
		if s.Busy {
			status = "Connecting to ACP"
		}
		if s.Preview != nil && !s.Connected && s.Activity != "" {
			status = clean(s.Activity)
		}
		if s.Connected {
			status = "● ACP connected"
		}
		if s.Usage.Used != nil && s.Usage.Size != nil {
			status += fmt.Sprintf(" · %.1fK / %.1fK", float64(*s.Usage.Used)/1000, float64(*s.Usage.Size)/1000)
		}
		warn = s.Usage.Warning
		if (s.Busy || m.working) && !m.plannerWaiting() {
			status += " · " + m.spin.View() + " " + clean(s.Activity)
		}
		if s.Error != "" {
			status = clean(s.Error)
			warn = true
		}
		if m.page == "preview" && s.Preview != nil {
			title = clean(s.Preview.Title)
			v := m.markdown(-1, s.Preview.PreviewBody(), w-4)
			body = rows(v, w-4, h-4, m.offset, false)
			footer = status + separator + keyLabel(publishKey) + " Create & queue · " + keyLabel(saveDraftKey) + " Draft · " + reviseKey + " Revise · Esc back"
			break
		}
		if len(s.Messages) == 0 && !m.plannerWaiting() {
			label := "Request"
			if s.Draft > 0 {
				label = "Draft description · Ctrl+T read"
			}
			body = m.theme.highlight().Render(label) + "\n\n" + m.input.View()
		} else {
			lines, anchor, limit, height := m.transcript(w, h)
			top := max(0, min(limit, anchor+m.offset))
			visible := lines[top:min(top+height, len(lines))]
			history := strings.Join(visible, "\n") + strings.Repeat("\n", height-len(visible))
			if m.plannerWaiting() {
				activity := clean(s.Activity)
				switch {
				case m.pendingMessage != "":
					activity = "Sending to planner…"
				case activity == "" || activity == "ACP connected":
					activity = "Waiting for planner…"
				}
				body = history + "\n" + m.spin.View() + " " + fit(activity, max(1, w-8))
				footer = status + separator + "Esc back · PgUp/PgDn read"
				return
			}
			label := "Your reply"
			if s.Error != "" {
				label = "Follow up"
			}
			body = history + "\n" + m.theme.highlight().Render(label) + fit("  ·  PgUp/PgDn read conversation", max(0, w-14)) + "\n" + m.input.View()
		}
		pos := ""
		if m.input.Value() != "" {
			pos = fmt.Sprintf(" · line %d/%d", m.input.Line()+1, m.input.LineCount())
			if m.input.ScrollYOffset() > 0 {
				pos += fmt.Sprintf(" · %.0f%% scrolled", 100*m.input.ScrollPercent())
			}
		}
		actions := []string{"Esc back"}
		if len(s.Messages) > 0 {
			actions = append(actions, "Ctrl+G prepare")
		}
		if _, ok := m.closableDraft(); ok {
			actions = append(actions, keyLabel(closeDraftKey)+" close draft")
		}
		if s.Connected && !s.Busy && !m.working {
			actions = append(actions, keyLabel(sendKey)+" send")
		}
		actions = append(actions, "Enter newline")
		if !s.Busy && !m.working {
			actions = append(actions, keyLabel(saveDraftKey)+" draft")
		}
		footer = status + pos + separator + strings.Join(actions, " · ")
		if s.Preview != nil {
			footer += " · " + keyLabel(previewKey) + " preview"
		}
	case "receipt":
		body = m.receiptBody(w)
		if m.showReceiptURL {
			footer = toggleURLKey + " Hide URL · " + copyURLKey + " Copy · Esc"
			height := max(1, h-2)
			if receiptScrollLimit(body, height) > 0 {
				footer += " · ↑/↓"
			}
			body = rows(body, w-4, height, m.offset, false)
		} else if m.receipt.URL != "" {
			footer += " · " + toggleURLKey + " Show URL"
		}
	case "details":
		title, body, footer = m.watchPanel(w, h)
	}
	return
}

func (m *Model) receiptBody(w int) string {
	body := "Saved"
	if target := m.receipt.URL; target != "" {
		label := "Open issue"
		if m.receipt.Issue > 0 {
			label = fmt.Sprintf("Open issue #%d ↗", m.receipt.Issue)
		}
		body += "\n\n" + terminalLink(target, label)
		if m.showReceiptURL {
			body = ansi.Wrap(body, max(1, w-4), " ")
			body += "\n\n" + ansi.Hardwrap(target, max(1, w-4), true)
		}
	}
	return body
}

func receiptScrollLimit(body string, height int) int {
	return max(0, strings.Count(body, "\n")+1-height)
}

func terminalLink(target, label string) string {
	if !validReceiptURL(target) {
		return label
	}
	return ansi.SetHyperlink(target) + label + ansi.ResetHyperlink()
}

func validReceiptURL(target string) bool {
	if strings.ContainsFunc(target, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return false
	}
	u, err := url.Parse(target)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return false
		}
	} else if host == "" || strings.ContainsAny(host, "[]:") || !validReceiptIPv4Host(host) {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	_, err = url.QueryUnescape(u.RawQuery)
	return err == nil
}

// Browsers treat a domain ending in a number as an IPv4 address, including
// abbreviated, octal and hexadecimal forms.
// https://url.spec.whatwg.org/#concept-ipv4-parser
func validReceiptIPv4Host(host string) bool {
	parts := strings.Split(strings.TrimSuffix(host, "."), ".")
	last := parts[len(parts)-1]
	if _, numeric := receiptIPv4Number(last); !numeric &&
		(last == "" || strings.Trim(last, "0123456789") != "") {
		return true
	}
	if len(parts) > 4 {
		return false
	}
	for i, part := range parts {
		limit := uint64(256)
		if i == len(parts)-1 {
			// The last component fills all remaining octets.
			limit = 1 << (8 * (5 - len(parts)))
		}
		number, numeric := receiptIPv4Number(part)
		if !numeric || number >= limit {
			return false
		}
	}
	return true
}

func receiptIPv4Number(part string) (uint64, bool) {
	if part == "" {
		return 0, false
	}
	base, digits := 10, "0123456789"
	switch {
	case strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X"):
		part, base, digits = part[2:], 16, "0123456789abcdefABCDEF"
	case len(part) > 1 && part[0] == '0':
		part, base, digits = part[1:], 8, "01234567"
	}
	if strings.Trim(part, digits) != "" {
		return 0, false
	}
	if part == "" {
		return 0, true
	}
	number, err := strconv.ParseUint(part, base, 32)
	if err != nil {
		// The component is numeric even when its value overflows IPv4.
		return 1 << 32, true
	}
	return number, true
}

// Anchor a new turn at the beginning of the latest message. Page keys
// scroll on either side of it without moving the reply cursor.
func (m *Model) transcript(w, h int) (lines []string, anchor, limit, height int) {
	if m.splitPlannerFooter(w) {
		h--
	}
	height = max(1, h-3-m.input.Height())
	messages := m.session.Messages
	if m.plannerWaiting() {
		height = max(1, h-3)
		if m.pendingMessage != "" {
			messages = append(slices.Clone(messages), protocol.Message{Role: "You", Text: m.pendingMessage})
		}
	}
	for i, msg := range messages {
		if i > 0 {
			lines = append(lines, "")
		}
		anchor = len(lines)
		lines = append(lines, m.theme.highlight().Render(clean(msg.Role)))
		var body string
		if msg.Role == "Planner" {
			body = m.markdown(i, msg.Text, w-4)
		} else {
			body = ansi.Wrap(clean(msg.Text), max(1, w-4), " ")
		}
		lines = append(lines, strings.Split(body, "\n")...)
	}
	return lines, anchor, max(anchor, len(lines)-height), height
}

func projectLabel(j protocol.Job) string {
	if j.ProjectName != "" {
		return strings.Join(strings.Fields(clean(j.ProjectName)), " ")
	}
	return fmt.Sprintf("Project %d", j.Project)
}

func repairCount(j protocol.Job) string {
	if j.RepairLimit == nil {
		return fmt.Sprintf("%d used", j.Rounds)
	}
	return fmt.Sprintf("%d/%d", j.Rounds, *j.RepairLimit)
}

func contextGauge(u pricing.Usage) string {
	if u.Used == nil || u.Size == nil {
		return "Context unavailable"
	}
	return fmt.Sprintf("Context %.1fK / %.1fK", float64(*u.Used)/1000, float64(*u.Size)/1000)
}
