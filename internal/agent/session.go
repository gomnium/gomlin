package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/acp"
	"github.com/gomnium/gomlin/internal/activity"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/pricing"
	"os"
	"strings"
	"sync"
	"time"
)

// Interrupted indicates a turn that ended without a workflow decision.
type Interrupted struct{ DeniedTool, Detail string }

func (e *Interrupted) Error() string {
	if e.DeniedTool != "" {
		msg := "Agent turn cancelled after Gomlin declined permission: " + e.DeniedTool
		if e.Detail != "" {
			msg += "\n" + e.Detail
		}
		return msg
	}
	return "Agent turn cancelled; the adapter did not report a cause"
}

type Session struct {
	runtime   *acp.AgentRuntime
	profile   acp.Profile
	threshold int
	mu        sync.RWMutex
	usage     pricing.Usage
}

func Open(ctx context.Context, workspace string, r config.Role, p config.Profile) (*Session, error) {
	return OpenWithAccess(ctx, workspace, r, p, "", nil)
}

func OpenWithAccess(ctx context.Context, workspace string, r config.Role, p config.Profile, permissions string, sessionEnv []string) (*Session, error) {
	profile := acp.Profile{PermissionProfile: permissions, ID: r.Agent, Provider: p.Provider, Binary: p.Command[0], Args: p.Command[1:], Model: r.Model, Kind: r.Kind, Effort: r.Effort}
	setup, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	env, e := profile.Prepare(os.Environ())
	if e != nil {
		return nil, e
	}
	rt, e := acp.Start(ctx, acp.Config{Command: p.Command, Env: append(env, sessionEnv...), Workspace: workspace, AgentID: r.Agent, JobID: r.Kind, ObserveActivity: true})
	if e != nil {
		return nil, e
	}
	caps, e := rt.Initialize(setup)
	if e == nil {
		_, e = rt.NewSession(setup)
	}
	if e == nil {
		_, e = profile.Select(setup, rt)
	}
	if e != nil {
		rt.Close()
		return nil, profile.AuthFailure(caps, e)
	}
	return &Session{runtime: rt, profile: profile, threshold: p.ContextWarning}, nil
}
func (s *Session) LiveOutput() activity.Snapshot {
	out := s.runtime.LiveOutput()
	out.ContextWarningTokens = s.threshold
	return out
}
func (s *Session) Close() { s.runtime.Close() }
func (s *Session) Status() (acp.Activity, pricing.Usage) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime.Activity(), s.usage
}
func (s *Session) Prompt(ctx context.Context, text string) (string, error) {
	return s.prompt(ctx, text, false)
}

// PromptFinal returns the final root assistant message for a structured workflow
// decision. Interactive callers use Prompt to keep their whole conversation.
func (s *Session) PromptFinal(ctx context.Context, text string) (string, error) {
	return s.prompt(ctx, text, true)
}

func (s *Session) prompt(ctx context.Context, text string, finalOnly bool) (string, error) {
	type reply struct {
		v acp.PromptResult
		e error
	}
	done := make(chan reply, 1)
	go func() { v, e := s.runtime.Prompt(ctx, text); done <- reply{v, e} }()
	var b strings.Builder
	var lastMessageID string
	var finalOffset int
	var toolSinceMessage bool
	record := func(ev acp.Event) error {
		switch ev.Kind {
		case "agent_message_chunk":
			var x struct {
				MessageID string `json:"messageId"`
				Content   struct{ Type, Text string }
			}
			if e := json.Unmarshal(ev.Update, &x); e != nil {
				return e
			}
			if x.Content.Type == "text" && x.Content.Text != "" {
				separator := ""
				newMessage := x.MessageID != "" && x.MessageID != lastMessageID
				if lastMessageID != "" && newMessage {
					separator = "\n\n"
				}
				if newMessage || (x.MessageID == "" && toolSinceMessage) {
					finalOffset = b.Len() + len(separator)
				}
				if x.MessageID != "" {
					lastMessageID = x.MessageID
				}
				toolSinceMessage = false
				if b.Len()+len(separator)+len(x.Content.Text) > 1<<20 {
					return errors.New("agent reply exceeded 1 MiB")
				}
				b.WriteString(separator)
				b.WriteString(x.Content.Text)
			}
		case "tool_call", "tool_call_update":
			toolSinceMessage = true
		case "usage_update":
			s.mu.Lock()
			s.usage.Update(ev.Update, s.threshold)
			s.mu.Unlock()
		}
		return nil
	}
	events := s.runtime.Events()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				events = nil
			} else if e := record(ev); e != nil {
				s.runtime.Cancel()
				return "", e
			}
		case r := <-done:
			for {
				select {
				case ev, ok := <-events:
					if !ok {
						events = nil
					} else if e := record(ev); e != nil {
						return "", e
					}
				default:
					goto drained
				}
			}
		drained:
			if r.e != nil {
				return "", s.profile.Failure(r.e)
			}
			// A cancelled turn can still have a billable prompt response.
			s.mu.Lock()
			s.usage.Turn(r.v.Usage)
			s.mu.Unlock()
			if r.v.StopReason == "cancelled" {
				return "", &Interrupted{DeniedTool: r.v.DeniedTool, Detail: r.v.DenialDetail}
			}
			if r.v.StopReason != "end_turn" {
				return "", fmt.Errorf("agent stopped: %s", r.v.StopReason)
			}
			if finalOnly {
				return b.String()[finalOffset:], nil
			}
			return b.String(), nil
		case <-ctx.Done():
			s.runtime.Cancel()
			return "", ctx.Err()
		}
	}
}
