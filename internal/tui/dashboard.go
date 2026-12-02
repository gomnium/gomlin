package tui

import (
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"context"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/protocol"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

type item struct {
	id                 int64
	title, description string
}

func (i item) Title() string       { return clean(i.title) }
func (i item) Description() string { return clean(i.description) }
func (i item) FilterValue() string { return i.title + " " + i.description }

type project struct {
	ID                         int64
	Name, Description, Account string
}
type issue struct {
	ID          int64
	Title, Body string
}
type tick struct{}
type splashElapsed struct{}

const splashMinimum = 1200 * time.Millisecond

type result struct {
	kind  string
	gen   int
	value any
	err   error
}
type savedEditor struct {
	page string
	text textarea.Model
}
type Model struct {
	arcade                      arcade
	watch                       ticketWatch
	theme                       Theme
	rendered                    map[int]renderedMessage
	ctx                         context.Context
	api                         *client.Client
	w, h, tab, row, offset, gen int
	page, err, action           string
	overviewErr                 string
	errKind                     string
	ready, working, splashShown bool
	helpOpen, polling           bool
	helpOffset                  int
	pendingMessage              string
	status                      protocol.Overview
	build                       buildinfo.Info
	picker                      list.Model
	input                       textarea.Model
	spin                        spinner.Model
	project, draft              item
	confirm                     *draftConfirmation
	session                     protocol.Conversation
	job                         protocol.Job
	saved                       *savedEditor
	receipt                     protocol.SaveResult
	showReceiptURL              bool
}

func New(ctx context.Context, c *client.Client, theme Theme) *Model {
	pick := theme.picker()
	pick.SetShowTitle(false)
	pick.SetShowHelp(false)
	pick.SetShowStatusBar(false)
	pick.DisableQuitKeybindings()
	t := theme.editor()
	t.Placeholder = "Describe the change you want…"
	t.Focus()
	sp := spinner.New()
	sp.Style = theme.highlight()
	return &Model{theme: theme, ctx: ctx, api: c, picker: pick, input: t, spin: sp, page: "splash", w: 80, h: 24}
}
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}
func (m *Model) rpc(kind string, work func() (any, error)) tea.Cmd {
	gen := m.gen
	return func() tea.Msg { v, e := work(); return result{kind, gen, v, e} }
}
func (m *Model) refresh() tea.Cmd {
	return m.rpc("overview", func() (any, error) {
		var v protocol.Overview
		e := m.api.JSON(m.ctx, "GET", "overview", nil, &v)
		return v, e
	})
}
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.spin.Tick, tea.Tick(splashMinimum, func(time.Time) tea.Msg { return splashElapsed{} }), m.connect())
}
func (m *Model) connect() tea.Cmd {
	return m.rpc("connect", func() (any, error) {
		var v buildinfo.Info
		e := m.api.JSON(m.ctx, "GET", "status", nil, &v)
		return v, e
	})
}
func later() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tick{} }) }
func (m *Model) pollSession() tea.Cmd {
	if m.polling || m.session.ID == "" {
		return nil
	}
	m.polling = true
	id := m.session.ID
	return m.rpc("session", func() (any, error) {
		var s protocol.Conversation
		e := m.api.JSON(m.ctx, "GET", "sessions/"+url.PathEscape(id), nil, &s)
		return s, e
	})
}
func (m *Model) closeSession() tea.Cmd {
	id := m.session.ID
	m.session = protocol.Conversation{}
	m.rendered = nil
	m.pendingMessage = ""
	m.polling = false
	if id == "" {
		return nil
	}
	return func() tea.Msg { _ = m.api.JSON(m.ctx, "DELETE", "sessions/"+url.PathEscape(id), nil, nil); return nil }
}

// Close releases an open interactive planner when the terminal client exits.
func (m *Model) Close() {
	if close := m.closeSession(); close != nil {
		close()
	}
}
func (m *Model) reset() tea.Cmd {
	m.gen++
	m.polling = false
	m.err = ""
	m.working = false
	m.offset = 0
	if m.saved != nil {
		m.page = m.saved.page
		m.input = m.saved.text
		m.saved = nil
		return nil
	}
	m.page = ""
	return m.closeSession()
}
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch x := msg.(type) {
	case arcadeTick:
		if x.generation == m.arcade.generation && m.arcadePlaying() {
			m.arcade.game.Tick()
			return m, m.arcadeTick()
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.w = x.Width
		m.h = x.Height
		m.size()
		if m.page == "arcade" && m.arcadeTooSmall() && !m.arcade.game.State().Paused {
			m.arcade.game.Pause()
			m.arcade.generation++
		}
		return m, nil
	case splashElapsed:
		m.splashShown = true
		if m.page == "splash" && m.ready && m.err == "" {
			m.page = ""
		}
		return m, nil
	case tick:
		cmds := []tea.Cmd{m.refresh(), m.pollActivity()}
		if m.session.ID != "" && !m.working {
			cmds = append(cmds, m.pollSession())
		}
		return m, tea.Batch(cmds...)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(x)
		return m, cmd
	case activityResult:
		m.updateActivity(x)
		return m, nil
	case result:
		return m, m.receive(x)
	case tea.KeyPressMsg:
		return m, m.key(x)
	}
	var cmd tea.Cmd
	if m.helpOpen || m.confirm != nil {
		// A filter search can finish while Help owns the keyboard.
		if _, ok := msg.(list.FilterMatchesMsg); !ok {
			return m, nil
		}
	}
	if m.page == "answer" || (m.page == "edit" && !m.plannerWaiting() && !m.working) {
		m.input, cmd = m.input.Update(msg)
	} else if m.isPicker() {
		m.picker, cmd = m.picker.Update(msg)
	}
	return m, cmd
}
func (m *Model) receive(x result) tea.Cmd {
	if x.kind == "overview" {
		if x.err != nil {
			m.overviewErr = x.err.Error()
			m.ready = false
			if m.page == "splash" {
				m.err = m.overviewErr
				return nil
			}
		} else {
			if m.page == "splash" {
				m.err = ""
			}
			m.overviewErr = ""
			m.status = x.value.(protocol.Overview)
			if m.page == "details" {
				for _, j := range m.status.Jobs {
					if j.ID == m.job.ID {
						m.refreshTicket(j)
						break
					}
				}
			}
			m.row = min(m.row, max(0, len(m.jobs())-1))
			m.ready = true
			if m.page == "attention" {
				items := m.attentionItems()
				if !slices.Equal(items, m.picker.Items()) {
					return tea.Batch(m.picker.SetItems(items), later())
				}
			}
			if m.page == "splash" && m.splashShown {
				m.page = ""
			}
		}
		return later()
	}
	if x.gen != m.gen {
		if x.kind == "opened" && x.err == nil {
			id := x.value.(protocol.Conversation).ID
			return func() tea.Msg { _ = m.api.JSON(m.ctx, "DELETE", "sessions/"+id, nil, nil); return nil }
		}
		return nil
	}
	if x.kind == "draftClosed" {
		if m.confirm == nil {
			return nil
		}
		if x.err != nil {
			m.confirm.busy = false
			m.confirm.err = x.err.Error()
			return nil
		}
		m.confirm = nil
		m.draft = item{}
		return m.backToDrafts()
	}
	if x.kind == "session" {
		m.polling = false
	} else {
		m.working = false
	}
	if x.err != nil {
		if x.kind == "sent" {
			m.pendingMessage = ""
		}
		m.errKind, m.err = x.kind, x.err.Error()
		return nil
	}
	if x.kind != "session" || m.errKind == "session" {
		m.err = ""
	}
	switch x.kind {
	case "connect":
		m.build = x.value.(buildinfo.Info)
		return m.refresh()
	case "projects", "drafts":
		m.page = x.kind
		items := x.value.([]list.Item)
		cmd := m.picker.SetItems(items)
		selected := m.draft.id
		if x.kind == "projects" {
			selected = m.project.id
		}
		m.picker.Select(0)
		for i, it := range items {
			if it.(item).id == selected {
				m.picker.Select(i)
				break
			}
		}
		return cmd
	case "opened":
		m.session = x.value.(protocol.Conversation)
		m.page = "edit"
		if m.session.Preview != nil {
			m.page = "preview"
		}
		m.input.MaxHeight = 0
		m.input.DynamicHeight = false
		m.input.Placeholder = "Describe the change you want…"
		m.input.SetValue(m.session.Input)
		if m.session.Draft != 0 {
			m.input.MoveToBegin()
		}
		m.offset = 0
		m.size()
		return m.input.Focus()
	case "session":
		s := x.value.(protocol.Conversation)
		if s.ID != m.session.ID {
			return nil
		}
		if len(s.Messages) > len(m.session.Messages) {
			m.offset = 0
		}
		if len(s.Messages) != 0 {
			m.input.Placeholder = "Reply to the planner…"
		}
		had := m.session.Preview != nil
		m.session = s
		if !had && s.Preview != nil && m.page == "edit" && m.input.Value() == "" {
			m.page = "preview"
			m.offset = 0
		}
		m.size()
	case "sent":
		m.session.Messages = append(m.session.Messages, protocol.Message{Role: "You", Text: m.pendingMessage})
		m.pendingMessage = ""
		m.session.Busy = true
		m.session.Preview = nil
		m.session.Error = ""
		m.session.Activity = "Waiting for planner…"
		m.input.SetValue("")
		m.size()
		return m.pollSession()
	case "published":
		m.page = "receipt"
		m.receipt = x.value.(protocol.SaveResult)
		if !validReceiptURL(m.receipt.URL) {
			m.receipt.URL = ""
		}
		m.showReceiptURL = false
		m.offset = 0
		return m.closeSession()
	case "answered":
		return m.reset()
	case "reviewRetried":
		return m.refresh()
	}
	return nil
}
func (m *Model) isPicker() bool {
	return m.page == "projects" || m.page == "drafts" || m.page == "attention"
}
func (m *Model) openProjects() tea.Cmd {
	m.gen++
	m.page = "projects"
	m.working = true
	m.err = ""
	m.picker.ResetFilter()
	m.picker.SetItems(nil)
	m.size()
	return m.rpc("projects", func() (any, error) {
		var v []project
		if e := m.api.JSON(m.ctx, "GET", "projects", nil, &v); e != nil {
			return nil, e
		}
		a := make([]list.Item, 0, len(v))
		for _, p := range v {
			name := p.Name
			if p.Account != "" {
				name = p.Account + " / " + name
			}
			a = append(a, item{p.ID, name, p.Description})
		}
		return a, nil
	})
}
func (m *Model) openDrafts() tea.Cmd {
	m.gen++
	m.err = ""
	m.working = true
	m.offset = 0
	m.picker.ResetFilter()
	pid := m.project.id
	m.page = "drafts"
	m.picker.SetItems(nil)
	m.size()
	return m.rpc("drafts", func() (any, error) {
		var d []issue
		e := m.api.JSON(m.ctx, "GET", fmt.Sprintf("projects/%d/drafts", pid), nil, &d)
		a := []list.Item{item{0, "New ticket", "Start a planner conversation"}}
		for _, t := range d {
			a = append(a, item{t.ID, t.Title, fmt.Sprintf("Draft #%d", t.ID)})
		}
		return a, e
	})
}
func (m *Model) choose() tea.Cmd {
	if m.picker.FilterState() == list.Filtering {
		return nil
	}
	v, ok := m.picker.SelectedItem().(item)
	if !ok {
		return nil
	}
	m.picker.ResetFilter()
	m.working = true
	switch m.page {
	case "projects":
		m.project = v
		m.draft = item{}
		return m.openDrafts()
	case "drafts":
		m.draft = v
		pid := m.project.id
		m.page = "opening"
		return m.rpc("opened", func() (any, error) {
			var s protocol.Conversation
			e := m.api.JSON(m.ctx, "POST", "sessions", map[string]int64{"project": pid, "draft": v.id}, &s)
			return s, e
		})
	case "attention":
		m.working = false
		for _, j := range m.status.Jobs {
			if int64(j.ID) == v.id {
				if j.Status != "needs input" {
					return m.openDetails(j)
				}
				return m.feedback(j, "answer")
			}
		}
	}
	return nil
}
func (m *Model) feedback(j protocol.Job, action string) tea.Cmd {
	m.page = "answer"
	m.action = action
	m.job = j
	m.input = m.theme.editor()
	m.input.Placeholder = "Write your reply…"
	m.size()
	return m.input.Focus()
}
func (m *Model) attentionItems() []list.Item {
	var a []list.Item
	for _, j := range m.status.Jobs {
		if j.NeedsAttention() {
			a = append(a, item{int64(j.ID), j.Title, fmt.Sprintf("%s #%d · %s", projectLabel(j), j.Issue, j.Stage)})
		}
	}
	return a
}

func (m *Model) attention() tea.Cmd {
	a := m.attentionItems()
	if len(a) == 0 {
		return nil
	}
	if m.page == "edit" {
		m.saved = &savedEditor{m.page, m.input}
	}
	m.page = "attention"
	m.picker.ResetFilter()
	m.picker.SetItems(a)
	if len(a) == 1 {
		return m.choose()
	}
	return nil
}
func (m *Model) plannerWaiting() bool {
	return m.pendingMessage != "" || (m.session.Busy && len(m.session.Messages) > 0)
}

func (m *Model) send() tea.Cmd {
	return m.sendTask("")
}
func (m *Model) sendTask(task string) tea.Cmd {
	text := m.input.Value()
	if task == "draft_tickets" && strings.TrimSpace(text) == "" && (len(m.session.Messages) > 0 || m.session.Input != "") {
		text = "Prepare a ticket proposal from our discussion."
	}
	if strings.TrimSpace(text) == "" || m.working {
		return nil
	}
	if m.page == "answer" {
		m.working = true
		path := fmt.Sprintf("jobs/%d/%s", m.job.ID, m.action)
		return m.rpc("answered", func() (any, error) { return nil, m.api.JSON(m.ctx, "POST", path, map[string]string{"text": text}, nil) })
	}
	if m.session.Busy || !m.session.Connected {
		return nil
	}
	// Discard any GET started before this POST. Its idle snapshot describes
	// the previous turn and must not reopen the editor during this send.
	m.gen++
	m.polling = false
	m.pendingMessage = text
	m.offset = 0
	m.err = ""
	m.working = true
	path := "sessions/" + m.session.ID + "/messages"
	return m.rpc("sent", func() (any, error) {
		return nil, m.api.JSON(m.ctx, "POST", path, map[string]string{"text": text, "task": task}, nil)
	})
}
func (m *Model) save(action string) tea.Cmd {
	if m.working || m.session.Busy {
		return nil
	}
	text := m.input.Value()
	id := m.session.ID
	m.working = true
	return m.rpc("published", func() (any, error) {
		var v protocol.SaveResult
		e := m.api.JSON(m.ctx, "POST", "sessions/"+id+"/save", map[string]string{"action": action, "text": text}, &v)
		return v, e
	})
}
func (m *Model) jobs() []protocol.Job {
	var out []protocol.Job
	for _, j := range m.status.Jobs {
		history := j.InHistory()
		if (m.tab == 2) == history && (m.tab != 1 || j.Live != nil) {
			out = append(out, j)
		}
	}
	return out
}
func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.helpOpen {
		switch key {
		case backKey, helpKey, helpFunctionKey:
			m.helpOpen = false
			if m.page == "arcade" {
				return m.arcadeTick()
			}
		case "up", "k":
			m.helpOffset = max(0, m.helpOffset-1)
		case "down", "j":
			m.scrollHelp(1)
		case "pgup":
			m.scrollHelp(-max(1, m.h/2))
		case "pgdown":
			m.scrollHelp(max(1, m.h/2))
		}
		return nil
	}
	if key == helpFunctionKey || (key == helpKey && m.questionOpensHelp()) {
		m.helpOffset = 0
		m.helpOpen = true
		if m.page == "arcade" {
			m.arcade.generation++
		}
		return nil
	}
	if m.confirm != nil {
		return m.confirmationKey(key)
	}
	if m.page == "arcade" {
		return m.arcadeKey(key)
	}
	if key == closeDraftKey {
		if target, ok := m.closableDraft(); ok {
			m.confirm = &draftConfirmation{target: target}
			return nil
		}
	}
	if m.page == "details" && m.watchKey(key) {
		return nil
	}
	if key == backKey {
		if m.isPicker() && m.picker.FilterState() != list.Unfiltered {
			m.picker.ResetFilter()
			return nil
		}
		if m.page != "" {
			return m.back()
		}
		return nil
	}
	if m.page == "receipt" {
		switch key {
		case toggleURLKey:
			if m.receipt.URL != "" {
				m.showReceiptURL = !m.showReceiptURL
				m.offset = 0
			}
		case copyURLKey:
			if m.showReceiptURL && m.receipt.URL != "" {
				return tea.SetClipboard(m.receipt.URL)
			}
		case "up", "down":
			if m.showReceiptURL {
				w, h := m.dimensions()
				limit := receiptScrollLimit(m.receiptBody(w), max(1, h-2))
				m.offset = min(m.offset, limit)
				if key == "up" {
					m.offset = max(0, m.offset-1)
				} else {
					m.offset = min(limit, m.offset+1)
				}
			}
		}
		return nil
	}
	if m.page == "" {
		switch key {
		case quitKey:
			return tea.Quit
		case arcadeKey:
			return m.openArcade()
		case createKey:
			m.project, m.draft = item{}, item{}
			return m.openProjects()
		case attentionKey, attentionEditKey:
			return m.attention()
		case "1", "2", "3":
			m.tab = int(key[0] - '1')
			m.row = 0
		case "left", "right", "tab":
			if key == "left" {
				m.tab = (m.tab + 2) % 3
			} else {
				m.tab = (m.tab + 1) % 3
			}
			m.row = 0
		case "down", "j":
			m.row = min(m.row+1, max(0, len(m.jobs())-1))
		case "up", "k":
			m.row = max(0, m.row-1)
		case "enter":
			jobs := m.jobs()
			if len(jobs) > 0 {
				return m.openDetails(jobs[min(m.row, len(jobs)-1)])
			}
		}
		return nil
	}
	if m.page == "splash" {
		if key == "r" && m.err != "" {
			m.err = ""
			return m.connect()
		}
		if key == quitKey {
			return tea.Quit
		}
		return nil
	}
	if m.isPicker() {
		if m.working {
			return nil
		}
		if key == "enter" && m.picker.FilterState() != list.Filtering {
			return m.choose()
		}
		var cmd tea.Cmd
		m.picker, cmd = m.picker.Update(k)
		return cmd
	}
	if m.page == "details" {
		if key == retryReviewKey && m.job.CanRetryReview && !m.working {
			m.working = true
			path := fmt.Sprintf("jobs/%d/retry-review", m.job.ID)
			return m.rpc("reviewRetried", func() (any, error) {
				return nil, m.api.JSON(m.ctx, "POST", path, nil, nil)
			})
		}
		if key == changesKey && (m.job.Status == "ready to merge" || m.job.Status == "blocked") {
			return m.feedback(m.job, "changes")
		}
		if key == attentionKey && m.job.Status == "needs input" {
			return m.feedback(m.job, "answer")
		}
	}
	if m.page == "edit" || m.page == "answer" {
		switch key {
		case prepareKey:
			if m.page == "edit" {
				return m.sendTask("draft_tickets")
			}
		case sendKey:
			return m.send()
		case saveDraftKey:
			if m.page == "edit" {
				return m.save("draft")
			}
		case previewKey:
			if m.page == "edit" && !m.plannerWaiting() && !m.working {
				if m.session.Preview != nil {
					m.page, m.offset = "preview", 0
				} else if m.session.Draft > 0 && len(m.session.Messages) == 0 {
					m.page, m.offset = "draft-read", 0
				}
			}
		case attentionEditKey:
			if m.page == "edit" && !m.working {
				return m.attention()
			}
		case "pgup", "pgdown":
			if m.page == "edit" && (len(m.session.Messages) > 0 || m.pendingMessage != "") {
				w, h := m.dimensions()
				_, start, limit, height := m.transcript(w, h)
				step := max(1, height-1)
				if key == "pgup" {
					step = -step
				}
				m.offset = min(limit-start, max(-start, m.offset+step))
			} else if key == "pgup" {
				m.input.PageUp()
			} else {
				m.input.PageDown()
			}
		default:
			if m.page == "edit" && (m.plannerWaiting() || m.working) {
				return nil
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(k)
			return cmd
		}
		return nil
	}
	if m.page == "draft-read" {
		w, h := m.dimensions()
		height := max(1, h-3)
		limit := max(0, strings.Count(m.markdown(-1, m.input.Value(), w-4), "\n")+1-height)
		switch key {
		case "up":
			m.offset--
		case "down":
			m.offset++
		case "pgup":
			m.offset -= max(1, height-1)
		case "pgdown":
			m.offset += max(1, height-1)
		case previewKey, reviseKey:
			return m.back()
		}
		m.offset = max(0, min(limit, m.offset))
		return nil
	}
	if m.page == "preview" {
		switch key {
		case publishKey:
			return m.save("queue")
		case saveDraftKey:
			return m.save("draft")
		case reviseKey:
			m.page = "edit"
			return m.input.Focus()
		}
	}
	switch key {
	case "down", "pgdown":
		m.offset += 3
	case "up", "pgup":
		m.offset = max(0, m.offset-3)
	}
	return nil
}
func (m *Model) dimensions() (int, int) {
	return max(1, min(m.w-2, max(64, min(124, m.w*82/100)))), max(1, min(m.h-2, max(18, min(42, m.h*84/100))))
}
func (m *Model) splitPlannerFooter(width int) bool {
	return width < 100 && (m.page == "edit" || m.page == "preview")
}
func (m *Model) size() {
	w, h := m.dimensions()
	m.picker.SetSize(max(1, w-4), max(1, h-5))
	if m.splitPlannerFooter(w) {
		h--
	}
	n := max(1, h-5)
	m.input.DynamicHeight = m.page == "edit" && len(m.session.Messages) > 0
	m.input.MaxHeight = 0
	if m.input.DynamicHeight {
		m.input.MinHeight = 2
		m.input.MaxHeight = max(2, n/2)
		// Bubbles otherwise uses the display cap as a cap on inserted lines.
		m.input.MaxContentHeight = math.MaxInt
	} else if m.page == "answer" {
		n = max(2, n/2)
	}
	m.input.SetWidth(max(1, w-4))
	if !m.input.DynamicHeight {
		m.input.SetHeight(n)
	}
}
