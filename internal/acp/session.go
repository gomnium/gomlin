package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Session identifies an adapter-owned conversation. Keep this record private
// with the job that created it if the conversation needs to be restored.
type Session struct {
	ID        string `json:"session_id"`
	JobID     string `json:"job_id"`
	Workspace string `json:"workspace"`
	AgentID   string `json:"agent_id"`
}

// Event preserves the complete ACP update, including unknown update kinds.
type Event struct {
	SessionID string
	Kind      string
	Update    json.RawMessage
}

// PromptResult holds the v1 completion and optional adapter metadata.
type PromptResult struct {
	DenialDetail string          `json:"-"`
	DeniedTool   string          `json:"-"`
	StopReason   string          `json:"stopReason"`
	Usage        json.RawMessage `json:"usage,omitempty"`
	Meta         json.RawMessage `json:"_meta,omitempty"`
}

var (
	ErrNotInitialized = errors.New("ACP runtime must be initialized")
	ErrSessionActive  = errors.New("ACP runtime already has a session")
	ErrNoPrompt       = errors.New("ACP runtime has no pending prompt")
	ErrNoSession      = errors.New("ACP runtime has no session")
	ErrSessionScope   = errors.New("ACP session record must match this job, worktree, and adapter")
)

// Events delivers updates in wire order, including conversation replay during
// LoadSession. Drain it concurrently for long exchanges. A full buffer fails
// the connection and preserves all previously queued events.
func (r *AgentRuntime) Events() <-chan Event { return r.events }

type sessionParams struct {
	AdditionalDirectories []string `json:"additionalDirectories,omitempty"`
	ID                    string   `json:"sessionId,omitempty"`
	Workspace             string   `json:"cwd"`
	MCPServers            []string `json:"mcpServers"`
}

// NewSession starts an empty conversation in the configured worktree.
func (r *AgentRuntime) NewSession(ctx context.Context) (Session, error) {
	if !r.operation.TryLock() {
		return Session{}, ErrBusy
	}
	defer r.operation.Unlock()
	if err := r.canOpenSession(); err != nil {
		return Session{}, err
	}
	var result sessionSettings
	if err := r.call(ctx, "session/new", sessionParams{Workspace: r.config.Workspace, MCPServers: []string{}, AdditionalDirectories: r.config.AdditionalDirectories}, &result); err != nil {
		return Session{}, err
	}
	r.settings = result
	return Session{ID: r.session(), Workspace: r.config.Workspace, JobID: r.config.JobID, AgentID: r.config.AgentID}, nil
}

// LoadSession restores a job's known session. It prefers history replay when
// loadSession is advertised and otherwise uses negotiated session/resume.
func (r *AgentRuntime) LoadSession(ctx context.Context, session Session) error {
	if !r.operation.TryLock() {
		return ErrBusy
	}
	defer r.operation.Unlock()
	if err := r.canOpenSession(); err != nil {
		return err
	}
	if session.ID == "" || session.JobID != r.config.JobID || session.AgentID != r.config.AgentID ||
		session.Workspace != r.config.Workspace {
		return ErrSessionScope
	}
	caps := r.capabilities.Load()
	method := "session/load"
	if !caps.LoadSession {
		if !caps.ResumeSession {
			return &CapabilityError{Capability: "loadSession"}
		}
		method = "session/resume"
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// session/load streams history before sending its response. Bind the ID
	// first so replay can be routed and checked just like live updates.
	r.mu.Lock()
	r.sessionID = session.ID
	r.mu.Unlock()
	var result sessionSettings
	err := r.call(ctx, method, sessionParams{ID: session.ID, Workspace: r.config.Workspace, MCPServers: []string{}, AdditionalDirectories: r.config.AdditionalDirectories}, &result)
	if err != nil {
		// Failed replay can leave a partially restored conversation.
		r.stop(err)
	} else {
		r.settings = result
	}
	return err
}

type CapabilityError struct {
	Capability string
}

func (e *CapabilityError) Error() string {
	return "ACP adapter does not advertise " + e.Capability + " or sessionCapabilities.resume; start a new session or select an adapter that supports restoration"
}

func (r *AgentRuntime) canOpenSession() error {
	if err := context.Cause(r.life); err != nil {
		return err
	}
	if r.capabilities.Load() == nil {
		return ErrNotInitialized
	}
	if r.session() != "" {
		return ErrSessionActive
	}
	return nil
}

// Prompt sends a baseline text prompt. The returned stop reason determines how
// the turn ended. Drain Events concurrently for long exchanges.
func (r *AgentRuntime) Prompt(ctx context.Context, text string) (PromptResult, error) {
	if !r.operation.TryLock() {
		return PromptResult{}, ErrBusy
	}
	defer r.operation.Unlock()
	if err := context.Cause(r.life); err != nil {
		return PromptResult{}, err
	}
	id := r.session()
	if id == "" {
		return PromptResult{}, ErrNoSession
	}
	if len(text) >= maxFrameBytes {
		return PromptResult{}, &ProtocolError{"session/prompt", "outgoing JSON-RPC frame exceeds limit"}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := r.request(ctx, "session/prompt", map[string]any{
		"sessionId": id,
		"prompt":    []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return PromptResult{}, err
	}

	msg, err := r.receive(ctx, req, req.cancelRequested)
	var callerErr error
	if err != nil && context.Cause(r.life) == nil {
		callerErr = ctx.Err()
		msg, err = r.cancelPrompt(req, id)
	}
	if err != nil {
		if callerErr != nil {
			return PromptResult{}, callerErr
		}
		return PromptResult{}, err
	}

	var result PromptResult
	err = msg.decode(req.method, &result)
	result.DeniedTool = req.deniedTool
	result.DenialDetail = req.denialDetail
	if err == nil {
		switch result.StopReason {
		case "end_turn", "max_tokens", "max_turn_requests", "refusal", "cancelled":
		default:
			err = &ProtocolError{"session/prompt", "invalid or missing v1 stopReason"}
		}
	}
	var protocol *ProtocolError
	if errors.As(err, &protocol) {
		r.stop(err)
	}
	if callerErr != nil {
		return PromptResult{}, callerErr
	}
	return result, err
}

// Cancel requests cancellation of the pending prompt. Prompt waits for the
// adapter's final response after a complete write. An interrupted partial
// frame or a missing final response closes the runtime.
func (r *AgentRuntime) Cancel() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := context.Cause(r.life); err != nil {
		return err
	}
	req := r.pending
	if req == nil || req.cancelPrompt == nil {
		return ErrNoPrompt
	}
	req.cancelPrompt()
	return nil
}

func (r *AgentRuntime) cancelPrompt(req *request, id string) (message, error) {
	// Give the adapter an independent chance to interrupt its own work after
	// the caller abandons the prompt. Never reuse a session with a dangling turn.
	grace, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	params, _ := json.Marshal(struct {
		ID string `json:"sessionId"`
	}{id})
	err := r.send(grace, message{Method: "session/cancel", Params: params})
	if err != nil {
		r.stop(err)
		return message{}, err
	}
	msg, err := r.receive(grace, req, nil)
	if err != nil {
		err = fmt.Errorf("ACP session/cancel: waiting for prompt completion: %w", err)
		r.stop(err)
	}
	return msg, err
}

// OnPermission installs a one-shot-choice handler. Without one the runtime rejects requests.
// The handler must return when ctx ends. Persistent permission options are never selected.
func (r *AgentRuntime) OnPermission(handler func(context.Context, json.RawMessage) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.permission = handler
}
