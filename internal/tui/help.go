package tui

import (
	"strings"

	"charm.land/bubbles/v2/list"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Each view supplies a topic. Opening Help leaves the underlying page,
// selection, editor and session active.
type shortcut struct{ keys, action string }
type helpTopic struct {
	title string
	rows  []shortcut
}

func (t *helpTopic) add(keys, action string) {
	t.rows = append(t.rows, shortcut{keys, action})
}
func (m *Model) questionOpensHelp() bool {
	if m.confirm != nil {
		return true
	}
	if m.isPicker() {
		return m.picker.FilterState() != list.Filtering
	}
	if m.page == "answer" || (m.page == "edit" && !m.plannerWaiting() && !m.working) {
		if m.input.Value() == "" {
			return true
		}
		// A freshly reopened draft is prefilled, with the cursor at its start.
		return m.page == "edit" && m.session.Draft != 0 && len(m.session.Messages) == 0 &&
			m.input.Line() == 0 && m.input.Column() == 0 && m.input.Value() == m.session.Input
	}
	return true
}
func (m *Model) helpHint() string {
	if m.questionOpensHelp() {
		return helpKey + " Help"
	}
	return strings.ToUpper(helpFunctionKey) + " Help"
}

func (m *Model) activeHelp() helpTopic {
	var t helpTopic
	if c := m.confirm; c != nil {
		t.title = "Leave planner"
		action := "Discard unsaved changes and go back"
		if c.target.id != 0 {
			t.title = "Close draft"
			action = "Close the displayed draft"
		}
		if !c.busy {
			t.add(confirmKey, action)
			t.add("Enter / Esc / n", "Cancel")
		}
		return t
	}
	switch m.page {
	case "":
		t.title = []string{"Overview", "Live jobs", "History"}[m.tab]
		t.add(createKey, "Create a ticket")
		t.add(attentionKey+" / "+keyLabel(attentionEditKey), "Open a ticket needing attention")
		t.add("1–3 / Tab", "Switch dashboard tab")
		t.add("← / →", "Previous or next tab")
		t.add("↑/k  ↓/j", "Select a ticket")
		t.add("Enter", "View selected ticket")
		t.add(quitKey, "Close dashboard")
	case "arcade":
		t.title = "Gomlin Blocks"
		t.add("← / →", "Move")
		t.add("↑ / X", "Rotate clockwise")
		t.add("Z", "Rotate counterclockwise")
		t.add("↓", "Soft drop")
		t.add("Space", "Hard drop")
		t.add("p", "Pause or resume")
		t.add("r", "Restart")
		t.add("1–3", "Return to a dashboard tab")
		t.add("Esc", "Return to the dashboard")
		t.add(quitKey, "Close dashboard")
	case "splash":
		t.title = "Startup"
		if m.err != "" {
			t.add("r", "Retry connection")
		}
		t.add(quitKey, "Close dashboard")
	case "projects", "drafts", "attention":
		switch m.page {
		case "projects":
			t.title = "Choose a project"
		case "drafts":
			t.title = "Choose a draft"
		case "attention":
			t.title = "Needs input"
		}
		if m.working {
			break
		}
		if m.picker.FilterState() == list.Filtering {
			t.add("Enter", "Apply filter")
			t.add("Esc", "Clear filter")
			break
		}
		t.add("↑/k  ↓/j", "Move selection")
		t.add("PgUp / PgDn", "Previous or next page")
		t.add("Home / End", "First or last item")
		t.add("/", "Filter the list")
		t.add("Enter", "Open selection")
		if m.picker.FilterState() == list.FilterApplied {
			t.add("Esc", "Clear filter")
		}
	case "opening":
		t.title = "Opening planner"
	case "edit":
		t.title = "Create a ticket"
		if m.session.Draft > 0 {
			t.title = "Reopened draft"
		}
		if m.plannerWaiting() {
			t.title = "Waiting for planner"
			t.add("PgUp / PgDn", "Read the conversation")
		} else if !m.working {
			if len(m.session.Messages) > 0 {
				t.title = "Planner conversation"
			}
			if m.session.Connected && !m.session.Busy {
				t.add(sendKey, "Send to planner")
				t.add(prepareKey, "Prepare ticket proposal")
			}
			t.add("Enter", "Insert a newline")
			if !m.session.Busy {
				t.add(saveDraftKey, "Save as draft")
			}
			if len(m.session.Messages) > 0 {
				t.add("PgUp / PgDn", "Read the conversation")
			} else {
				t.add("PgUp / PgDn", "Move through the request")
			}
			if m.session.Preview != nil {
				t.add(previewKey, "Open ticket preview")
			} else if m.session.Draft > 0 && len(m.session.Messages) == 0 {
				t.add(previewKey, "Read formatted draft")
			}
		}
		if !m.working {
			t.add(attentionEditKey, "Open a ticket needing attention")
		}
	case "draft-read":
		t.title = "Read draft"
		t.add("↑ / ↓  PgUp / PgDn", "Scroll through the draft")
	case "preview":
		t.title = "Ticket preview"
		t.add(publishKey, "Create and queue")
		t.add(saveDraftKey, "Save as draft")
		t.add(reviseKey, "Revise with the planner")
		t.add("↑ / ↓  PgUp / PgDn", "Scroll through the preview")
	case "answer":
		t.title = "Ticket feedback"
		t.add(sendKey, "Send feedback")
		t.add("Enter", "Insert a newline")
		t.add("PgUp / PgDn", "Move through your answer")
	case "details":
		t.title = "Ticket details"
		t.add("← / →", "Select Live activity or History")
		if m.job.MR > 0 {
			t.add("U", "Open or close the merge request URL")
		}
		t.add("↑ / ↓", "Select an agent or saved session")
		t.add("Enter / Esc", "Open the selected record or return to the list")
		t.add("PgUp / PgDn", "Scroll output, session details, blocker text or the merge request URL")
		t.add("F", "Follow the latest output")
		if m.job.CanRetryReview {
			t.add(retryReviewKey, "Retry review")
		}
		switch m.job.Status {
		case "ready to merge", "blocked":
			t.add(changesKey, "Request changes")
		case "needs input":
			t.add(attentionKey, "Answer the question")
		}
	case "receipt":
		t.title = "Saved ticket"
		if m.receipt.URL != "" {
			t.add(toggleURLKey, "Show or hide the issue URL")
			if m.showReceiptURL {
				t.add(copyURLKey, "Copy the full issue URL")
				t.add("↑ / ↓", "Scroll a long revealed URL")
			}
		}
	}
	if _, ok := m.closableDraft(); ok {
		t.add(closeDraftKey, "Close draft with confirmation")
	}
	if m.page != "" && m.page != "splash" && !(m.isPicker() && m.picker.FilterState() != list.Unfiltered) {
		switch m.page {
		case "details":
			if m.watch.sessionDetails {
				t.add(backKey, "Back to sessions")
			} else if m.watch.details {
				t.add(backKey, "Back to agents")
			} else {
				t.add(backKey, "Close ticket")
			}
		case "drafts":
			t.add(backKey, "Back to projects")
		case "edit", "opening":
			t.add(backKey, "Back to drafts and New ticket")
		case "preview", "draft-read":
			t.add(backKey, "Back to planner")
		default:
			t.add(backKey, "Close dialog")
		}
	}
	if !m.questionOpensHelp() {
		t.add(helpFunctionKey, "Open Help while typing")
	} else {
		t.add(helpKey+" / "+keyLabel(helpFunctionKey), "Open Help")
	}
	t.add("ctrl+c", "Exit the dashboard")
	return t
}

func keyLabel(key string) string {
	switch {
	case strings.HasPrefix(key, "ctrl+"):
		return "Ctrl+" + strings.ToUpper(strings.TrimPrefix(key, "ctrl+"))
	case key == "esc":
		return "Esc"
	case strings.HasPrefix(key, "f") && len(key) == 2:
		return strings.ToUpper(key)
	}
	return key
}

func (m *Model) helpLayout() (title string, lines []string, w, h int) {
	t := m.activeHelp()
	title = "Help · " + t.title
	col := 0
	for _, r := range t.rows {
		col = max(col, lg.Width(keyLabel(r.keys)))
	}
	desired := 0
	for _, r := range t.rows {
		desired = max(desired, col+2+lg.Width(r.action)+4)
	}
	w = max(1, min(desired, 64, m.w-4))
	for _, r := range t.rows {
		keys := keyLabel(r.keys)
		var row string
		if w-4-col >= 12 {
			row = m.theme.highlight().Render(keys) + strings.Repeat(" ", col-lg.Width(keys)+2) + r.action
		} else {
			row = m.theme.highlight().Render(keys) + "  " + r.action
		}
		lines = append(lines, strings.Split(ansi.Wrap(row, max(1, w-4), " "), "\n")...)
	}
	h = max(1, min(len(lines)+2, m.h-2))
	return
}
func (m *Model) scrollHelp(delta int) {
	_, lines, _, h := m.helpLayout()
	m.helpOffset = min(max(0, len(lines)-max(1, h-2)), max(0, m.helpOffset+delta))
}
func (m *Model) helpView() string {
	title, lines, w, h := m.helpLayout()
	room := max(1, h-2)
	top := min(m.helpOffset, max(0, len(lines)-room))
	footer := "Esc / ? close"
	if len(lines) > room {
		footer += " · ↑/↓ scroll"
	}
	return m.theme.dialog(title, strings.Join(lines[top:min(top+room, len(lines))], "\n"), footer, "", w, h, false)
}
