package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A zero target confirms leaving unsaved work. A positive ID identifies the
// exact provider issue shown in the close prompt, even if selection changes.
type draftConfirmation struct {
	target item
	busy   bool
	err    string
}

func (m *Model) closableDraft() (item, bool) {
	if m.working {
		return item{}, false
	}
	switch m.page {
	case "drafts":
		v, ok := m.picker.SelectedItem().(item)
		return v, ok && v.id > 0 && m.picker.FilterState() != list.Filtering
	case "edit", "preview":
		return m.draft, m.draft.id > 0 && m.session.Draft == m.draft.id && m.session.Published == ""
	}
	return item{}, false
}

func (m *Model) hasUnsavedPlannerWork() bool {
	return m.input.Value() != m.session.Input || m.pendingMessage != "" || len(m.session.Messages) > 0
}

func (m *Model) backToDrafts() tea.Cmd {
	close := m.closeSession()
	return tea.Batch(close, m.openDrafts())
}

func (m *Model) back() tea.Cmd {
	switch m.page {
	case "draft-read":
		m.page, m.offset = "edit", 0
		m.size()
		return m.input.Focus()
	case "drafts":
		return m.openProjects()
	case "opening":
		return m.backToDrafts()
	case "preview":
		if m.working { // Wait for the publication receipt.
			return nil
		}
		if m.session.Activity == "Resume approved publication" {
			return m.backToDrafts()
		}
		m.page = "edit"
		m.size()
		return m.input.Focus()
	case "edit":
		if m.working && m.pendingMessage == "" {
			return nil
		}
		if m.hasUnsavedPlannerWork() {
			m.confirm = &draftConfirmation{}
			return nil
		}
		return m.backToDrafts()
	}
	return m.reset()
}

func (m *Model) confirmationKey(key string) tea.Cmd {
	c := m.confirm
	if c.busy {
		return nil
	}
	switch key {
	case backKey, "enter", "n":
		m.confirm = nil
	case confirmKey:
		if c.target.id == 0 {
			m.confirm = nil
			return m.backToDrafts()
		}
		c.busy = true
		c.err = ""
		path := fmt.Sprintf("projects/%d/drafts/%d/close", m.project.id, c.target.id)
		return m.rpc("draftClosed", func() (any, error) { return nil, m.api.JSON(m.ctx, "POST", path, nil, nil) })
	}
	return nil
}

func (m *Model) confirmationView() string {
	c := m.confirm
	title, body, footer := "Leave without saving?", "Your changes in this planner session will be discarded.", "Enter/Esc keep editing · y leave"
	if c.target.id != 0 {
		title = "Close draft?"
		body = fmt.Sprintf("%s #%d\n%s\n\nYou can reopen this issue in the project to use the draft again.", clean(m.project.title), c.target.id, clean(c.target.title))
		if (m.page == "edit" || m.page == "preview") && m.hasUnsavedPlannerWork() {
			body += "\nUnsaved changes in this session will be discarded."
		}
		footer = "Enter/Esc keep draft · y close"
		if c.busy {
			footer = m.spin.View() + " Closing draft…"
		}
	}
	if c.err != "" {
		body += "\n\n" + clean(c.err)
	}
	w := max(1, min(62, m.w-2))
	lines := strings.Count(ansi.Wrap(body, max(1, w-4), " "), "\n") + 1
	h := max(1, min(m.h-2, lines+2))
	if lg.Width(footer)+4 > w && !c.busy {
		if c.target.id != 0 {
			footer = "Esc keep · y close"
		} else {
			footer = "Esc keep · y leave"
		}
	}
	return m.theme.dialog(title, body, footer, "", w, h, true)
}
