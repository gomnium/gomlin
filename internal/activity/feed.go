// Package activity keeps a bounded, in-memory view of operator-visible ACP events.
package activity

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/pricing"
)

const (
	maxAgents = 32
	maxEvents = 24
	maxTools  = 8
	maxText   = 4096
)

type Event struct {
	At    int64  `json:"at"`
	Label string `json:"label"`
}

type Tool struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status,omitempty"`
	Output   string `json:"output,omitempty"`
	streamed bool
}

type Context struct {
	Used int64 `json:"used"`
	Size int64 `json:"size"`
}

type Agent struct {
	Context     *Context `json:"context,omitempty"`
	ID          string   `json:"id"`
	Parent      string   `json:"parent,omitempty"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Message     string   `json:"message,omitempty"`
	MessageAt   int64    `json:"message_at,omitempty"`
	messageID   string
	messageOpen bool
	Tools       []Tool  `json:"tools,omitempty"`
	Events      []Event `json:"events,omitempty"`
}

type Snapshot struct {
	ContextWarningTokens int     `json:"context_warning_tokens,omitempty"`
	Agents               []Agent `json:"agents,omitempty"`
	Limited              bool    `json:"limited,omitempty"`
}

// Feed belongs to a single ACP transport. Its owner holds the transport lock.
type Feed struct {
	agents  []Agent
	limited bool
}

func (f *Feed) agent(id, parent string) *Agent {
	for i := range f.agents {
		if f.agents[i].ID == id {
			return &f.agents[i]
		}
	}
	if len(f.agents) >= maxAgents || len(id) > 256 {
		f.limited = true
		return nil
	}
	a := Agent{ID: id, Parent: parent, State: "unknown"}
	if parent != "" {
		a.Title = fmt.Sprintf("Subagent %d", len(f.agents))
	}
	f.agents = append(f.agents, a)
	return &f.agents[len(f.agents)-1]
}

func (a *Agent) event(at int64, label string) {
	if len(a.Events) == maxEvents {
		a.Events = slices.Delete(a.Events, 0, 1)
	}
	a.Events = append(a.Events, Event{at, label})
}

func tail(s string) string {
	if len(s) <= maxText {
		return s
	}
	start := len(s) - maxText
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return "…" + s[start:]
}

func label(s string) string {
	s = strings.Join(strings.Fields(visible(s)), " ")
	if len(s) <= 200 {
		return s
	}
	end := 200
	for !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}

// Redact common credential formats on assembled text, including values split
// across chunks. The raw JSON, environment and thought stream are never served.
var credentials = regexp.MustCompile(`(?i)((?:bearer|basic)\s+|(?:private-token|job-token|access_token|password|api[_-]?key)["']?\s*[:=]\s*["']?)[^\s"'&,;]+|(?:glpat-|glcbt-|glrt-|gh[pousr]_|github_pat_|sk-)[a-zA-Z0-9_-]{6,}|https?://[^/\s:@]+:[^@/\s]+@`)

func visible(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\n':
			return r
		case '\t':
			return ' '
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, ansi.Strip(s))
	return credentials.ReplaceAllString(s, "[redacted]")
}

func (f *Feed) Start(root string) {
	*f = Feed{}
	if a := f.agent(root, ""); a != nil {
		a.State = "running"
	}
}

func (f *Feed) Child(id, parent string, data []byte, now time.Time) {
	var u struct {
		Title *string
		State *stateUpdate
	}
	if json.Unmarshal(data, &u) != nil {
		return
	}
	a := f.agent(id, parent)
	if a == nil {
		return
	}
	if len(a.Events) == 0 {
		a.event(now.Unix(), "Subagent announced")
	}
	if u.Title != nil && strings.TrimSpace(*u.Title) != "" {
		a.Title = label(*u.Title)
	}
	if u.State != nil {
		a.updateState(*u.State, now)
	}
}

func (a *Agent) updateState(update stateUpdate, now time.Time) {
	state := update.State
	switch state {
	case "idle":
		switch update.StopReason {
		case "end_turn":
			state = "finished"
		case "cancelled":
			state = "cancelled"
		case "error":
			state = "failed"
		}
	case "running", "requires_action", "unknown":
	default:
		state = "unknown"
	}
	if state != a.State {
		a.State = state
		a.event(now.Unix(), strings.ReplaceAll(state, "_", " "))
	}
}

func (f *Feed) Observe(id, parent, kind string, data []byte, now time.Time) {
	switch kind {
	case "agent_message_chunk", "tool_call", "tool_call_update", "session_info_update", "state_update", "usage_update":
	default:
		return
	}
	a := f.agent(id, parent)
	if a == nil {
		return
	}
	switch kind {
	case "usage_update":
		var usage pricing.Usage
		usage.Update(data, 0)
		if usage.Used != nil && usage.Size != nil {
			a.Context = &Context{Used: *usage.Used, Size: *usage.Size}
		}
	case "agent_message_chunk":
		var u struct {
			MessageID string
			Content   struct{ Type, Text string }
		}
		if json.Unmarshal(data, &u) != nil || u.Content.Type != "text" || u.Content.Text == "" {
			return
		}
		if (u.MessageID == "" && !a.messageOpen) || (u.MessageID != "" && a.messageID != u.MessageID) {
			a.Message = ""
			a.event(now.Unix(), "Agent message")
		}
		a.messageOpen = true
		if len(u.MessageID) <= 256 {
			a.messageID = u.MessageID
		}
		a.Message = tail(a.Message + u.Content.Text)
		a.MessageAt = now.Unix()
	case "state_update":
		var state stateUpdate
		if json.Unmarshal(data, &state) == nil {
			a.updateState(state, now)
		}
	case "session_info_update":
		var u struct{ Title string }
		if parent != "" && json.Unmarshal(data, &u) == nil && u.Title != "" {
			a.Title = label(u.Title)
		}
	default:
		a.messageOpen = false
		a.observeTool(data, now.Unix())
	}
}

type stateUpdate struct{ State, StopReason string }

type toolUpdate struct {
	ToolCallID          string
	Kind, Title, Status string
	RawInput            json.RawMessage
	Content             []struct {
		Type    string
		Content struct{ Type, Text string }
	}
	Meta struct {
		Delta *struct {
			Data string
			ID   string `json:"terminal_id"`
		} `json:"terminal_output_delta"`
	} `json:"_meta"`
}

func (a *Agent) observeTool(data []byte, at int64) {
	var u toolUpdate
	if json.Unmarshal(data, &u) != nil || u.ToolCallID == "" || len(u.ToolCallID) > 256 {
		return
	}
	i := slices.IndexFunc(a.Tools, func(t Tool) bool { return t.ID == u.ToolCallID })
	if i < 0 {
		if len(a.Tools) == maxTools {
			a.Tools = slices.Delete(a.Tools, 0, 1)
		}
		a.Tools = append(a.Tools, Tool{ID: u.ToolCallID})
		i = len(a.Tools) - 1
	}
	t := a.Tools[i]
	title := label(u.Title)
	if u.Kind == "execute" && (title == "" || strings.EqualFold(title, "Run a command")) {
		var in struct {
			Command json.RawMessage
			Cmd     string
		}
		if json.Unmarshal(u.RawInput, &in) == nil {
			var command string
			_ = json.Unmarshal(in.Command, &command)
			if command == "" {
				command = in.Cmd
			}
			if command != "" {
				title = label(command)
			}
		}
	}
	if title == "" && t.Title == "" {
		title = label(u.Kind)
		if title == "" {
			title = "Tool call"
		}
	}
	changed := (title != "" && title != t.Title) || (u.Status != "" && u.Status != t.Status)
	if title != "" {
		t.Title = title
	}
	if u.Status != "" {
		t.Status = label(u.Status)
	}
	// ACP content on an update replaces the previous content. Codex's
	// advertised terminal_output_delta carries incremental output instead.
	if u.Content != nil {
		var parts []string
		for _, c := range u.Content {
			if c.Type == "content" && c.Content.Type == "text" {
				parts = append(parts, c.Content.Text)
			}
		}
		if len(parts) != 0 || !t.streamed {
			t.Output = tail(strings.Join(parts, "\n"))
		}
	}
	if d := u.Meta.Delta; d != nil && (d.ID == "" || d.ID == u.ToolCallID) {
		t.Output = tail(t.Output + d.Data)
		t.streamed = true
	}
	if changed {
		a.event(at, strings.TrimSpace(t.Status+"  "+t.Title))
	}
	// Most recently updated call is last, including interleaved calls.
	copy(a.Tools[i:], a.Tools[i+1:])
	a.Tools[len(a.Tools)-1] = t
}

func (f *Feed) Snapshot() Snapshot {
	s := Snapshot{Agents: slices.Clone(f.agents), Limited: f.limited}
	for i := range s.Agents {
		a := &s.Agents[i]
		if a.Context != nil {
			reading := *a.Context
			a.Context = &reading
		}
		a.Message = visible(a.Message)
		a.Events = slices.Clone(a.Events)
		a.Tools = slices.Clone(a.Tools)
		for j := range a.Tools {
			a.Tools[j].Output = visible(a.Tools[j].Output)
		}
	}
	return s
}
