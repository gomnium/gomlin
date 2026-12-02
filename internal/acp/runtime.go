// Package acp runs an ACP v1 adapter over newline-delimited JSON-RPC on stdio.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const protocolVersion = 1

// Config binds an adapter process to one job and worktree. Command is an
// executable and its arguments. Env is the complete child environment.
type Config struct {
	AdditionalDirectories []string
	// ObserveActivity enables read-only subagent announcements for an interactive session.
	ObserveActivity bool
	Command         []string
	Env             []string
	Workspace       string
	JobID           string
	AgentID         string
}

type AgentInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type PromptCapabilities struct {
	Image           bool `json:"image"`
	Audio           bool `json:"audio"`
	EmbeddedContext bool `json:"embeddedContext"`
}

type Capabilities struct {
	ProtocolVersion int
	AgentInfo       AgentInfo
	LoadSession     bool
	ResumeSession   bool
	Prompt          PromptCapabilities
	// Advertised and AuthMethods preserve optional v1 and extension fields
	// for the caller. Each snapshot owns its bytes.
	Advertised  json.RawMessage
	AuthMethods json.RawMessage
}

type ProtocolError struct {
	Method string
	Detail string
}

func (e *ProtocolError) Error() string { return fmt.Sprintf("ACP %s: %s", e.Method, e.Detail) }

var (
	ErrClosed = errors.New("ACP runtime closed")
	ErrBusy   = errors.New("ACP runtime already has an operation in progress")
)

type AgentRuntime struct {
	*transport
	operation    sync.Mutex
	config       Config
	capabilities atomic.Pointer[Capabilities]
	settings     sessionSettings // guarded by operation
}

// Start launches the configured executable without a shell. The runtime lasts
// until Close, process failure, or cancellation of ctx.
func Start(ctx context.Context, config Config) (*AgentRuntime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(config.Command) == 0 || config.Command[0] == "" || config.JobID == "" || config.AgentID == "" || !filepath.IsAbs(config.Workspace) {
		return nil, errors.New("ACP start requires a command, job ID, agent ID, and absolute worktree")
	}
	workspace, err := filepath.EvalSymlinks(config.Workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve ACP worktree: %w", err)
	}
	proc, err := startTransport(ctx, config.Command, config.Env, workspace, config.ObserveActivity)
	if err != nil {
		return nil, err
	}
	return &AgentRuntime{transport: proc, config: Config{
		AdditionalDirectories: append([]string(nil), config.AdditionalDirectories...),
		Workspace:             workspace, JobID: config.JobID, AgentID: config.AgentID,
	}}, nil
}

// Close gives the adapter a short chance to exit on stdin EOF, then
// terminates and reaps it. It is safe to call more than once.
func (r *AgentRuntime) Close() {
	r.cancel(ErrClosed)
	_ = r.in.Close()
	grace := time.NewTimer(250 * time.Millisecond)
	defer grace.Stop()
	select {
	case <-r.done:
	case <-grace.C:
		r.stop(ErrClosed)
		<-r.done
	}
}

// Initialize negotiates the ACP v1 protocol. A rejected handshake closes the
// runtime. Repeated calls after a successful handshake return the same snapshot.
func (r *AgentRuntime) Initialize(ctx context.Context) (Capabilities, error) {
	if !r.operation.TryLock() {
		return Capabilities{}, ErrBusy
	}
	defer r.operation.Unlock()
	if err := context.Cause(r.life); err != nil {
		return Capabilities{}, err
	}
	if caps, ok := r.Capabilities(); ok {
		return caps, nil
	}

	var result struct {
		ProtocolVersion int             `json:"protocolVersion"`
		AgentInfo       json.RawMessage `json:"agentInfo"`
		Capabilities    json.RawMessage `json:"agentCapabilities"`
		AuthMethods     json.RawMessage `json:"authMethods"`
	}
	clientCaps := map[string]any{}
	if r.children != nil {
		clientCaps["subagents"] = struct{}{}
		clientCaps["_meta"] = map[string]bool{"terminal_output_delta": true}
	}
	err := r.call(ctx, "initialize", map[string]any{
		"protocolVersion":    protocolVersion,
		"clientCapabilities": clientCaps,
		"clientInfo":         map[string]string{"name": "gomlin", "version": "1"},
	}, &result)
	if err == nil && result.ProtocolVersion != protocolVersion {
		err = &ProtocolError{"initialize", fmt.Sprintf("adapter reported protocol version %d, expected v1", result.ProtocolVersion)}
	}
	negotiated := Capabilities{
		ProtocolVersion: result.ProtocolVersion,
		Advertised:      result.Capabilities, AuthMethods: result.AuthMethods,
	}
	if err == nil {
		negotiated.AgentInfo, err = decodeAgentInfo(result.AgentInfo)
	}
	if err == nil {
		err = decodeAgentCapabilities(&negotiated)
	}
	if err == nil && len(result.AuthMethods) > 0 {
		err = validateAuthMethods(result.AuthMethods)
	}
	if err != nil {
		r.stop(err)
		return Capabilities{}, err
	}
	r.capabilities.Store(&negotiated)
	caps, _ := r.Capabilities()
	return caps, nil
}

func decodeAgentInfo(raw json.RawMessage) (AgentInfo, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return AgentInfo{}, nil
	}
	var info struct {
		Name    *string `json:"name"`
		Version *string `json:"version"`
	}
	if json.Unmarshal(raw, &info) != nil || info.Name == nil || info.Version == nil {
		return AgentInfo{}, &ProtocolError{"initialize", "agentInfo must contain string name and version fields"}
	}
	return AgentInfo{Name: *info.Name, Version: *info.Version}, nil
}

func decodeAgentCapabilities(caps *Capabilities) error {
	fields, err := capabilityObject(caps.Advertised, "agentCapabilities")
	if err != nil {
		return err
	}
	var prompt, mcp, session, auth map[string]json.RawMessage
	for _, group := range []struct {
		name string
		dst  *map[string]json.RawMessage
	}{
		{"promptCapabilities", &prompt},
		{"mcpCapabilities", &mcp},
		{"sessionCapabilities", &session},
		{"auth", &auth},
	} {
		*group.dst, err = capabilityObject(fields[group.name], group.name)
		if err != nil {
			return err
		}
	}
	// Omitted flags default to false. Explicit null is invalid in v1.
	for _, flag := range []struct {
		value json.RawMessage
		name  string
		dst   *bool
	}{
		{fields["loadSession"], "loadSession", &caps.LoadSession},
		{prompt["image"], "promptCapabilities.image", &caps.Prompt.Image},
		{prompt["audio"], "promptCapabilities.audio", &caps.Prompt.Audio},
		{prompt["embeddedContext"], "promptCapabilities.embeddedContext", &caps.Prompt.EmbeddedContext},
		{mcp["http"], "mcpCapabilities.http", nil},
		{mcp["sse"], "mcpCapabilities.sse", nil},
	} {
		switch string(flag.value) {
		case "", "false":
		case "true":
			if flag.dst != nil {
				*flag.dst = true
			}
		default:
			return &ProtocolError{"initialize", flag.name + " must be a boolean"}
		}
	}
	if resume := session["resume"]; len(resume) > 0 && string(resume) != "null" {
		if resume[0] != '{' {
			return &ProtocolError{"initialize", "sessionCapabilities.resume must be an object or null"}
		}
		caps.ResumeSession = true
	}
	return nil
}

func capabilityObject(raw json.RawMessage, name string) (map[string]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return nil, &ProtocolError{"initialize", name + " must be an object"}
	}
	return fields, nil
}

func validateAuthMethods(raw json.RawMessage) error {
	var methods []*struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	}
	if raw[0] != '[' || json.Unmarshal(raw, &methods) != nil {
		return &ProtocolError{"initialize", "invalid authMethods array"}
	}
	for _, method := range methods {
		if method == nil || method.ID == nil || method.Name == nil {
			return &ProtocolError{"initialize", "invalid authMethods entry; expected an object with id and name"}
		}
	}
	return nil
}

// Capabilities reports the negotiated capabilities once Initialize succeeds.
func (r *AgentRuntime) Capabilities() (Capabilities, bool) {
	negotiated := r.capabilities.Load()
	if negotiated == nil {
		return Capabilities{}, false
	}
	caps := *negotiated
	caps.Advertised = append(json.RawMessage(nil), caps.Advertised...)
	caps.AuthMethods = append(json.RawMessage(nil), caps.AuthMethods...)
	return caps, true
}

func (r *AgentRuntime) call(ctx context.Context, method string, params, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := r.request(ctx, method, params)
	if err != nil {
		return err
	}
	msg, err := r.receive(ctx, req, nil)
	if err != nil {
		r.stop(err)
		return err
	}
	err = msg.decode(method, dst)
	var protocol *ProtocolError
	if errors.As(err, &protocol) {
		r.stop(err)
	}
	return err
}
