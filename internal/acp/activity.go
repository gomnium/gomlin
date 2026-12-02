package acp

import (
	"encoding/json"
	"github.com/gomnium/gomlin/internal/activity"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Activity describes the observed root turn. Subagents counts distinct sessions
// announced on this connection, including ones that may already be idle.
type Activity struct {
	SessionID  string
	Connected  bool
	Title      string
	Detail     string
	Subagents  int
	LastUpdate time.Time
}

func (r *AgentRuntime) Activity() Activity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Activity{SessionID: r.sessionID, Connected: r.sessionID != "" && r.life.Err() == nil, Detail: r.activity, Title: r.sessionTitle, Subagents: len(r.children), LastUpdate: r.activityAt}
}

// LiveOutput copies the session-owned feed for the authenticated ticket endpoint.
func (r *AgentRuntime) LiveOutput() activity.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.feed.Snapshot()
}

// Report only the standard tool kind. Adapter titles, inputs and outputs can
// contain credentials or complete commands.
func toolAction(raw json.RawMessage) string {
	var tool struct{ Kind string }
	_ = json.Unmarshal(raw, &tool)
	switch tool.Kind {
	case "read":
		return "Read files"
	case "edit":
		return "Edit files"
	case "delete":
		return "Delete files"
	case "move":
		return "Move files"
	case "search":
		return "Search the checkout"
	case "execute":
		return "Run a command"
	case "fetch":
		return "Fetch a resource"
	default:
		return "Use a tool"
	}
}

// A file location is useful to the operator. Only show paths inside the checkout.
func (p *transport) toolActivity(update json.RawMessage) string {
	var tool struct {
		ID        string `json:"toolCallId"`
		Kind      string
		Status    string
		Locations []struct{ Path string }
	}
	_ = json.Unmarshal(update, &tool)
	label := toolAction(update)
	if tool.ID != "" && tool.ID == p.lastToolID && tool.Kind == "" {
		label = p.lastTool
	}
	if len(tool.Locations) > 0 && p.workspace != "" {
		path := tool.Locations[0].Path
		if filepath.IsAbs(path) {
			path, _ = filepath.Rel(p.workspace, path)
		}
		if filepath.IsLocal(path) && path != "." && len(path) <= 180 && strings.IndexFunc(path, unicode.IsControl) < 0 {
			label = toolAction(update) + " · " + filepath.Clean(path)
		}
	}
	p.lastToolID, p.lastTool = tool.ID, label
	switch tool.Status {
	case "in_progress":
		return label + " · in progress"
	case "completed", "failed", "pending":
		return label + " · " + tool.Status
	}
	return label
}

// routeEvent runs under mu. A child's messages must never enter the parent
// reply that the operator sees and can publish as a ticket.
func (p *transport) routeEvent(e Event) error {
	root := p.sessionID != "" && e.SessionID == p.sessionID
	if !root && p.children[e.SessionID] == "" {
		return &ProtocolError{"session/update", "update belongs to an unexpected session"}
	}
	if root && e.Kind == "session_info_update" {
		var meta struct{ Title json.RawMessage }
		if err := json.Unmarshal(e.Update, &meta); err == nil && len(meta.Title) != 0 {
			var title string
			if json.Unmarshal(meta.Title, &title) == nil {
				p.sessionTitle = title
			}
		}
	}
	if p.children == nil {
		return p.publish(e)
	}
	if e.Kind == "subagent_update" {
		var child struct {
			ID string `json:"sessionId"`
		}
		if json.Unmarshal(e.Update, &child) != nil || child.ID == "" || child.ID == p.sessionID || child.ID == e.SessionID {
			return &ProtocolError{"session/update", "invalid subagent association"}
		}
		if parent := p.children[child.ID]; parent != "" && parent != e.SessionID {
			return &ProtocolError{"session/update", "subagent belongs to a different parent"}
		}
		p.children[child.ID] = e.SessionID
		p.feed.Child(child.ID, e.SessionID, e.Update, time.Now())
		return nil
	}
	p.feed.Observe(e.SessionID, p.children[e.SessionID], e.Kind, e.Update, time.Now())
	if !root || p.pending == nil || p.pending.method != "session/prompt" {
		return nil
	}
	switch e.Kind {
	case "agent_message_chunk":
		p.activity = "Receiving agent reply"
	case "agent_thought_chunk":
		p.activity = "Agent is working"
	case "tool_call", "tool_call_update":
		p.activity = p.toolActivity(e.Update)
	default:
		return p.publish(e)
	}
	p.activityAt = time.Now()
	return p.publish(e)
}
