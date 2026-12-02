package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/activity"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const maxFrameBytes = 1 << 20

type ProcessError struct {
	Op  string
	Err error
}

func (e *ProcessError) Error() string {
	var exit *exec.ExitError
	if errors.As(e.Err, &exit) && exit.ExitCode() >= 0 {
		return fmt.Sprintf("ACP adapter %s failed (exit code %d)", e.Op, exit.ExitCode())
	}
	return "ACP adapter " + e.Op + " failed"
}
func (e *ProcessError) Unwrap() error { return e.Err }

// RPCError holds the adapter's response. Error deliberately omits the
// adapter-supplied message and data, which can contain private content.
type RPCError struct {
	Method  string          `json:"-"`
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e.Code == -32000 {
		return fmt.Sprintf("ACP %s requires adapter authentication (RPC %d)", e.Method, e.Code)
	}
	return fmt.Sprintf("ACP %s failed (RPC %d)", e.Method, e.Code)
}

type message struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

func (msg message) decode(method string, dst any) error {
	if len(msg.Error) > 0 {
		var fields struct {
			Code    *int            `json:"code"`
			Message *string         `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if json.Unmarshal(msg.Error, &fields) != nil || fields.Code == nil || fields.Message == nil {
			return &ProtocolError{method, "invalid JSON-RPC error response"}
		}
		return &RPCError{Method: method, Code: *fields.Code, Message: *fields.Message, Data: fields.Data}
	}
	if len(msg.Result) == 0 || msg.Result[0] != '{' || json.Unmarshal(msg.Result, dst) != nil {
		return &ProtocolError{method, "invalid JSON-RPC result"}
	}
	return nil
}

type request struct {
	id              string
	method          string
	response        chan message
	cancelRequested <-chan struct{}
	cancelPrompt    context.CancelFunc
	earlyEvents     []Event
	denialDetail    string
	deniedTool      string // written by the reader before it delivers the prompt response
}

const eventBuffer = 64

type transport struct {
	authKind  string // only the latest login kind, guarded by mu
	authReady chan struct{}

	permission func(context.Context, json.RawMessage) bool // guarded by mu

	events       chan Event
	sessionID    string // protected by mu
	sessionTitle string
	feed         activity.Feed
	children     map[string]string // child to parent, only for clients observing activity
	workspace    string
	lastToolID   string
	lastTool     string
	activity     string
	activityAt   time.Time
	in, out      *os.File
	life         context.Context
	cancel       context.CancelCauseFunc
	done         chan struct{}
	lifetime     io.Closer
	exited       chan struct{}
	exitErr      error // published by closing exited

	writeGate chan struct{}
	mu        sync.Mutex
	nextID    uint64
	pending   *request
}

func startTransport(ctx context.Context, argv, env []string, cwd string, observe bool) (*transport, error) {
	childIn, in, err := os.Pipe()
	if err != nil {
		return nil, &ProcessError{"open stdin", err}
	}
	defer childIn.Close()
	out, childOut, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, &ProcessError{"open stdout", err}
	}
	defer childOut.Close()

	// The supervisor inherits adapter stdio, with stderr routed to the
	// null device. No adapter diagnostics are copied into Gomlin logs.
	wait, lifetime, err := startAdapter(ctx, argv, env, cwd, childIn, childOut)
	if err != nil {
		in.Close()
		out.Close()
		return nil, &ProcessError{"start", err}
	}
	life, cancel := context.WithCancelCause(context.Background())
	p := &transport{
		authReady: make(chan struct{}),
		workspace: cwd, in: in, out: out, life: life, cancel: cancel, done: make(chan struct{}),
		writeGate: make(chan struct{}, 1),
		events:    make(chan Event, eventBuffer),
		lifetime:  lifetime,
		exited:    make(chan struct{}),
	}
	if observe {
		p.children = make(map[string]string)
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(p.events)
		p.stop(p.read())
	}()
	go func() {
		p.exitErr = wait()
		close(p.exited)
		// Let the reader drain bytes already in the pipe, including the last
		// response. Cap the wait if a descendant kept the descriptor open.
		_ = out.SetReadDeadline(time.Now().Add(time.Second))
		<-readDone
		close(p.done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			p.stop(context.Cause(ctx))
		case <-life.Done():
		}
	}()
	return p, nil
}

func (p *transport) stop(err error) {
	p.cancel(err)
	_ = p.lifetime.Close()
	_ = p.in.Close()
	_ = p.out.Close()
}

func (p *transport) send(ctx context.Context, msg message) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	msg.Version = "2.0"
	payload, err := json.Marshal(msg)
	if err != nil {
		return &ProtocolError{msg.Method, "cannot encode JSON-RPC message"}
	}
	if len(payload) >= maxFrameBytes {
		return &ProtocolError{msg.Method, "outgoing JSON-RPC frame exceeds limit"}
	}
	select {
	case p.writeGate <- struct{}{}:
		defer func() { <-p.writeGate }()
	case <-p.life.Done():
		return context.Cause(p.life)
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := context.Cause(p.life); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = p.in.SetWriteDeadline(deadline)
	}
	interrupted := make(chan struct{})
	unwatch := context.AfterFunc(ctx, func() {
		if err := p.in.SetWriteDeadline(time.Now()); err != nil {
			// A synchronous Windows pipe has no write deadline. Terminating
			// the job closes its read endpoint and releases the pending write.
			p.stop(context.Cause(ctx))
		}
		close(interrupted)
	})
	_, err = p.in.Write(append(payload, '\n'))
	if !unwatch() {
		<-interrupted
	}
	_ = p.in.SetWriteDeadline(time.Time{})
	if err != nil {
		err = normalizePipeWriteError(err)
		cause := ctx.Err()
		brokenPipe := cause == nil && errors.Is(err, syscall.EPIPE)
		if brokenPipe {
			err = p.withExitStatus(ctx, err)
			cause = ctx.Err()
		}
		if cause == nil {
			cause = &ProcessError{"write to stdin", err}
		}
		p.stop(cause)
		terminal := context.Cause(p.life)
		var process *ProcessError
		if brokenPipe && errors.As(terminal, &process) {
			// The reader can report EOF before this write reports EPIPE.
			// Return the write failure with the shared exit status.
			return cause
		}
		return terminal
	}
	return nil
}

func (p *transport) request(ctx context.Context, method string, params any) (*request, error) {
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, &ProtocolError{method, "cannot encode request params"}
	}

	p.mu.Lock()
	p.nextID++
	id := fmt.Sprint(p.nextID)
	req := &request{id: id, method: method, response: make(chan message, 1)}
	if method == "session/prompt" {
		ctx, req.cancelPrompt = context.WithCancel(ctx)
		req.cancelRequested = ctx.Done()
	}
	p.pending = req
	if method == "session/prompt" && p.children != nil {
		p.lastToolID, p.lastTool = "", ""
		p.activity = "Waiting for agent reply"
		p.activityAt = time.Time{}
	}
	p.mu.Unlock()

	err = p.send(ctx, message{ID: json.RawMessage(id), Method: method, Params: payload})
	if err != nil {
		if req.cancelPrompt != nil {
			req.cancelPrompt()
		}
		p.mu.Lock()
		p.pending = nil
		p.mu.Unlock()
		return nil, err
	}
	return req, nil
}

var errCancelRequested = errors.New("ACP prompt cancellation requested")

func (p *transport) receive(ctx context.Context, req *request, cancelRequested <-chan struct{}) (message, error) {
	select {
	case msg := <-req.response:
		return msg, nil
	case <-p.life.Done():
	case <-ctx.Done():
	case <-cancelRequested:
	}
	// A response already read from stdout wins over a subsequent EOF.
	select {
	case msg := <-req.response:
		return msg, nil
	default:
	}
	if err := context.Cause(p.life); err != nil {
		return message{}, err
	}
	if err := ctx.Err(); err != nil {
		return message{}, err
	}
	return message{}, errCancelRequested
}

func (p *transport) withExitStatus(ctx context.Context, err error) error {
	// Pipe failure and process exit can arrive in either order. An
	// adapter can also close one of its pipes and continue running.
	grace := time.NewTimer(250 * time.Millisecond)
	defer grace.Stop()
	select {
	case <-p.exited:
	case <-p.life.Done():
	case <-ctx.Done():
	case <-grace.C:
	}
	select {
	case <-p.exited:
		if p.exitErr != nil {
			return errors.Join(err, p.exitErr)
		}
	default:
	}
	return err
}

func (p *transport) read() error {
	reader := bufio.NewReaderSize(p.out, maxFrameBytes)
	for {
		frame, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return &ProtocolError{"receive", "incoming JSON-RPC frame exceeds limit"}
		}
		if errors.Is(err, io.EOF) && len(frame) > 0 {
			return &ProtocolError{"receive", "unterminated JSON-RPC frame"}
		}
		if err != nil {
			return &ProcessError{"read from stdout", p.withExitStatus(p.life, err)}
		}

		var msg message
		if !utf8.Valid(frame) || json.Unmarshal(frame, &msg) != nil || msg.Version != "2.0" {
			return &ProtocolError{"receive", "invalid JSON-RPC 2.0 frame"}
		}
		if msg.Method != "" {
			if err := p.handleAdapterMessage(msg); err != nil {
				return err
			}
			continue
		}
		if err := p.handleResponse(msg); err != nil {
			return err
		}
	}
}

func (p *transport) session() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sessionID
}

func (p *transport) handleResponse(msg message) error {
	if len(msg.ID) == 0 || (len(msg.Result) == 0) == (len(msg.Error) == 0) || len(msg.Params) > 0 {
		return &ProtocolError{"receive", "invalid JSON-RPC response envelope"}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	req := p.pending
	if req == nil || req.id != string(msg.ID) {
		return &ProtocolError{"receive", "response ID does not match a pending request"}
	}
	if req.method == "session/new" && len(msg.Result) > 0 {
		var result struct {
			ID string `json:"sessionId"`
		}
		if msg.decode(req.method, &result) != nil || result.ID == "" {
			return &ProtocolError{req.method, "invalid or missing sessionId"}
		}
		p.sessionID = result.ID
		if p.children != nil {
			p.feed.Start(result.ID)
		}
		for _, event := range req.earlyEvents {
			if err := p.routeEvent(event); err != nil {
				return err
			}
		}
	}
	p.pending = nil
	if req.method == "session/prompt" {
		p.activity = ""
		p.activityAt = time.Time{}
	}
	req.response <- msg
	return nil
}

func (p *transport) handleAdapterMessage(msg message) error {
	if len(msg.Result) != 0 || len(msg.Error) != 0 {
		return &ProtocolError{"receive", "invalid JSON-RPC request or notification envelope"}
	}
	if len(msg.ID) != 0 {
		return p.replyToAdapter(msg)
	}
	if msg.Method == "_auth/status_update" {
		var status struct {
			AuthStatus struct{ Kind string } `json:"authStatus"`
		}
		if json.Unmarshal(msg.Params, &status) != nil || status.AuthStatus.Kind == "" {
			return &ProtocolError{msg.Method, "missing account kind"}
		}
		p.mu.Lock()
		if p.authKind == "" {
			close(p.authReady)
		}
		p.authKind = status.AuthStatus.Kind
		p.mu.Unlock()
		return nil
	}
	if msg.Method != "session/update" {
		return nil // Future or extension notifications.
	}
	var params struct {
		ID     string          `json:"sessionId"`
		Update json.RawMessage `json:"update"`
	}
	var update struct {
		Kind    string          `json:"sessionUpdate"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(msg.Params, &params) != nil || params.ID == "" ||
		json.Unmarshal(params.Update, &update) != nil || update.Kind == "" {
		return &ProtocolError{"session/update", "invalid session update"}
	}
	switch update.Kind {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		var block map[string]json.RawMessage
		var contentType string
		if json.Unmarshal(update.Content, &block) != nil || json.Unmarshal(block["type"], &contentType) != nil || contentType == "" {
			return &ProtocolError{"session/update", update.Kind + " requires a content block with a type"}
		}
		if contentType == "text" {
			var text *string
			if json.Unmarshal(block["text"], &text) != nil || text == nil {
				return &ProtocolError{"session/update", update.Kind + " text content requires a string text field"}
			}
		}
	case "tool_call", "tool_call_update":
		if err := validateToolEvent(update.Kind, params.Update); err != nil {
			return err
		}
	}
	event := Event{SessionID: params.ID, Kind: update.Kind, Update: params.Update}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessionID == "" && p.pending != nil && p.pending.method == "session/new" {
		// The agent may advertise session metadata before returning the ID.
		// Hold it until the response establishes which session owns it.
		if len(p.pending.earlyEvents) == eventBuffer {
			return &ProtocolError{"session/update", "too many updates before session ID"}
		}
		p.pending.earlyEvents = append(p.pending.earlyEvents, event)
		return nil
	}
	return p.routeEvent(event)
}

func validateToolEvent(kind string, raw json.RawMessage) error {
	var fields struct {
		ID    json.RawMessage `json:"toolCallId"`
		Title json.RawMessage `json:"title"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return &ProtocolError{"session/update", "invalid " + kind}
	}
	var id string
	if json.Unmarshal(fields.ID, &id) != nil || id == "" {
		return &ProtocolError{"session/update", kind + " requires a nonempty string toolCallId"}
	}
	if kind == "tool_call" {
		var title *string
		if json.Unmarshal(fields.Title, &title) != nil || title == nil {
			return &ProtocolError{"session/update", kind + " requires a string title"}
		}
	}
	return nil
}

func (p *transport) publish(event Event) error {
	select {
	case p.events <- event:
		return nil
	default:
		return &ProtocolError{"session/update", "event buffer full; drain Events during exchanges"}
	}
}

func (p *transport) replyToAdapter(msg message) error {
	first := msg.ID[0]
	if first != '"' && first != '-' && (first < '0' || first > '9') {
		return &ProtocolError{"receive", "invalid JSON-RPC request ID"}
	}
	reply := message{ID: msg.ID}
	switch msg.Method {
	case "session/request_permission":
		var params struct {
			ID      string          `json:"sessionId"`
			Tool    json.RawMessage `json:"toolCall"`
			Meta    json.RawMessage `json:"_meta"`
			Options []struct {
				ID   *string `json:"optionId"`
				Kind string  `json:"kind"`
			} `json:"options"`
		}
		err := json.Unmarshal(msg.Params, &params)
		p.mu.Lock()
		child := p.children[params.ID] != ""
		root := params.ID != "" && params.ID == p.sessionID
		p.mu.Unlock()
		if err != nil || (!root && !child) {
			reply.Error = json.RawMessage(`{"code":-32602,"message":"Invalid params"}`)
		} else {
			outcome := struct {
				Kind string  `json:"outcome"`
				ID   *string `json:"optionId,omitempty"`
			}{Kind: "cancelled"}
			if root && p.promptIsActive() {
				wanted := "reject_once"
				p.mu.Lock()
				handler, req := p.permission, p.pending
				p.mu.Unlock()
				allowID := ""
				for _, o := range params.Options {
					if o.Kind != "allow_once" || o.ID == nil || *o.ID == "" {
						continue
					}
					if allowID != "" {
						allowID = ""
						break
					}
					allowID = *o.ID
				}
				if handler != nil && req != nil && allowID != "" && len(params.Tool) > 0 {
					decision, cancel := context.WithCancel(p.life)
					go func() {
						select {
						case <-req.cancelRequested:
							cancel()
						case <-decision.Done():
						}
					}()
					if handler(decision, params.Tool) && decision.Err() == nil && p.promptIsActive() {
						wanted = "allow_once"
					}
					cancel()
				}
				for _, option := range params.Options {
					if option.Kind == wanted && option.ID != nil {
						outcome.Kind = "selected"
						outcome.ID = option.ID
						// Some adapters offer both a command refusal and a turn cancellation.
						// Prefer the refusal when both implement reject_once.
						if wanted != "reject_once" || *option.ID != "cancel" {
							break
						}
					}
				}
				if req != nil && wanted == "reject_once" {
					reason := "The configured permission handler declined this request."
					if handler == nil {
						reason = "Unattended Gomlin sessions decline requests for additional permission."
					} else if allowID == "" {
						reason = "The adapter offered no unambiguous one-time approval."
					}
					p.recordDenial(req, params.ID, params.Tool, params.Meta, reason)
				}
			} else if child && p.promptIsActive() {
				p.mu.Lock()
				req := p.pending
				p.mu.Unlock()
				p.recordDenial(req, params.ID, params.Tool, params.Meta, "Gomlin does not grant additional permissions to subagents.")
			}
			reply.Result, _ = json.Marshal(map[string]any{"outcome": outcome})
		}
	default:
		reply.Error = json.RawMessage(`{"code":-32601,"message":"Method not found"}`)
	}
	return p.send(p.life, reply)
}

func (p *transport) promptIsActive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil || p.pending.cancelRequested == nil {
		return false
	}
	select {
	case <-p.pending.cancelRequested:
		return false
	default:
		return true
	}
}

func (p *transport) recordDenial(req *request, session string, tool, meta json.RawMessage, reason string) {
	if req == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	detail := p.feed.PermissionText(session, tool, meta)
	if detail != "" {
		detail += "\n"
	}
	req.deniedTool = toolAction(tool)
	req.denialDetail = detail + "Gomlin policy: " + reason
}
