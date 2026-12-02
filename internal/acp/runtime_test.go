package acp_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/acp"
)

func start(t *testing.T, ctx context.Context, mode string, config acp.Config) *acp.AgentRuntime {
	t.Helper()
	config.Env = append(config.Env, "GORACE=atexit_sleep_ms=0")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config.Command = []string{exe, "-test.run=^TestAgentProcess$", "--", mode}
	rt, err := acp.Start(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestStartReportsAdapterLaunchFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	workspace := t.TempDir()
	rt, err := acp.Start(ctx, acp.Config{
		Command:   []string{filepath.Join(workspace, "missing-adapter")},
		Env:       []string{"GORACE=atexit_sleep_ms=0"},
		Workspace: workspace, JobID: "job", AgentID: "fake",
	})
	if rt != nil {
		rt.Close()
	}
	var process *acp.ProcessError
	if rt != nil || !errors.As(err, &process) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("start = %v, %v, want typed missing executable error", rt, err)
	}
}

func TestInitializeNegotiatesV1(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := start(t, ctx, "normal", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	caps, err := rt.Initialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if caps.ProtocolVersion != 1 || caps.AgentInfo != (acp.AgentInfo{Name: "fake-acp", Version: "1"}) || !caps.LoadSession || !caps.Prompt.Image {
		t.Fatalf("negotiated capabilities = %+v", caps)
	}
}

func initialized(t *testing.T, ctx context.Context, mode string, cfg acp.Config) *acp.AgentRuntime {
	t.Helper()
	rt := start(t, ctx, mode, cfg)
	if _, err := rt.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestPromptStreamsToolAndMessageUpdatesBeforeCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := initialized(t, ctx, "normal", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	session, err := rt.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	result, err := rt.Prompt(ctx, "hello")
	if err != nil || result.StopReason != "end_turn" {
		t.Fatalf("prompt = %+v, %v", result, err)
	}
	for _, kind := range []string{"agent_message_chunk", "tool_call", "tool_call_update"} {
		select {
		case event := <-rt.Events():
			if event.SessionID != session.ID || event.Kind != kind || len(event.Update) == 0 {
				t.Fatalf("update = %+v, want %s for %s", event, kind, session.ID)
			}
		default:
			t.Fatalf("update %s missing when prompt completed", kind)
		}
	}
}

func TestLoadSessionReplaysHistoryAndContinues(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"}
	first := initialized(t, ctx, "normal", cfg)
	record, err := first.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	restored := initialized(t, ctx, "normal", cfg)
	if err := restored.LoadSession(ctx, record); err != nil {
		t.Fatal(err)
	}
	select {
	case replay := <-restored.Events():
		if replay.SessionID != record.ID || replay.Kind != "user_message_chunk" {
			t.Fatalf("replay = %+v", replay)
		}
	default:
		t.Fatal("history missing when loading completed")
	}
	if result, err := restored.Prompt(ctx, "hello"); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("restored prompt = %+v, %v", result, err)
	}
}

func TestLoadSessionUsesNegotiatedResumeWithoutReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"}
	first := initialized(t, ctx, "resume-only", cfg)
	record, err := first.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	restored := initialized(t, ctx, "resume-only", cfg)
	if err := restored.LoadSession(ctx, record); err != nil {
		t.Fatal(err)
	}
	if result, err := restored.Prompt(ctx, "hello"); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("resumed prompt = %+v, %v", result, err)
	}
}

func TestLoadSessionRejectsUnsupportedCapability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"}
	rt := initialized(t, ctx, "no-load", cfg)
	canonical, err := filepath.EvalSymlinks(cfg.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	err = rt.LoadSession(ctx, acp.Session{ID: "prior", Workspace: canonical, JobID: cfg.JobID, AgentID: cfg.AgentID})
	var unsupported *acp.CapabilityError
	if !errors.As(err, &unsupported) || unsupported.Capability != "loadSession" {
		t.Fatalf("load = %v, want loadSession capability error", err)
	}
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatalf("new session after unsupported load: %v", err)
	}
}

func withSession(t *testing.T, ctx context.Context, mode string) *acp.AgentRuntime {
	t.Helper()
	rt := initialized(t, ctx, mode, acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestCancelStopsTheActivePrompt(t *testing.T) {
	for _, mode := range []string{"normal", "permission-during-cancel"} {
		t.Run(mode, func(t *testing.T) {
			testCancelStopsTheActivePrompt(t, mode)
		})
	}
}

func testCancelStopsTheActivePrompt(t *testing.T, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, mode)
	done := make(chan error, 1)
	go func() {
		result, err := rt.Prompt(ctx, "wait")
		if err == nil && result.StopReason != "cancelled" {
			err = errors.New("adapter did not confirm cancellation")
		}
		done <- err
	}()
	select {
	case event := <-rt.Events():
		if event.Kind != "tool_call" {
			t.Fatalf("waiting prompt event = %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("waiting for prompt to start:", ctx.Err())
	}
	if err := rt.Cancel(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Prompt(ctx, "hello"); err != nil {
		t.Fatalf("prompt after cancellation: %v", err)
	}
}

func TestCancelInterruptsPartialPromptWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "blocked-write")
	done := make(chan error, 1)
	go func() {
		_, err := rt.Prompt(ctx, strings.Repeat("x", 768<<10))
		done <- err
	}()
	select {
	case event := <-rt.Events():
		if event.Kind != "current_mode_update" {
			t.Fatalf("unexpected event: %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("adapter did not receive the start of the prompt")
	}
	if err := rt.Cancel(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("prompt = %v, want cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not interrupt prompt write")
	}
	if _, err := rt.Prompt(ctx, "hello"); !errors.Is(err, context.Canceled) {
		t.Fatalf("runtime with a partial frame remained usable: %v", err)
	}
}

func TestPromptDeadlineCancelsBeforeReusingSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "normal")
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, err := rt.Prompt(short, "wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("prompt = %v, want deadline exceeded", err)
	}
	if _, err := rt.Prompt(ctx, "hello"); err != nil {
		t.Fatalf("prompt after acknowledged timeout: %v", err)
	}
}

func TestPromptDeadlineClosesUnresponsiveAdapter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "ignore-cancel")
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, err := rt.Prompt(short, "wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("prompt = %v, want deadline exceeded", err)
	}
	for range rt.Events() {
		// The runtime closes the stream without an explicit Close.
	}
	if _, err := rt.Prompt(ctx, "hello"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("prompt after unacknowledged timeout = %v", err)
	}
}

func TestPermissionWithoutRejectOnceFailsClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "normal")
	if result, err := rt.Prompt(ctx, "permission"); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("prompt = %+v, %v", result, err)
	}
}

func TestPermissionDenialLetsTheActiveTurnContinue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "permission-denial")
	if result, err := rt.Prompt(ctx, "permission"); err != nil || result.StopReason != "end_turn" || result.DeniedTool != "Use a tool" {
		t.Fatalf("prompt after denial = %+v, %v, want end_turn", result, err)
	}
	select {
	case event := <-rt.Events():
		if event.Kind != "agent_message_chunk" || !strings.Contains(string(event.Update), "continuing the turn") {
			t.Fatalf("unexpected update after denial: %+v", event)
		}
	default:
		t.Fatal("adapter did not stream a message after denial")
	}
}

func TestInitializeReportsTypedFailure(t *testing.T) {
	for _, mode := range []string{"crash", "malformed", "mismatch", "rpc-error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rt := start(t, ctx, mode, acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
			_, err := rt.Initialize(ctx)
			var protocol *acp.ProtocolError
			var process *acp.ProcessError
			var rpc *acp.RPCError
			switch mode {
			case "crash":
				var exit *exec.ExitError
				if !errors.As(err, &process) || !errors.As(err, &exit) || exit.ExitCode() != 19 {
					t.Fatalf("crash = %v (cause %v), want process error with exit code 19", err, errors.Unwrap(err))
				}
			case "malformed", "mismatch":
				if !errors.As(err, &protocol) || (mode == "mismatch" && protocol.Method != "initialize") {
					t.Fatalf("%s = %v, want protocol error", mode, err)
				}
			case "rpc-error":
				if !errors.As(err, &rpc) || rpc.Code != -32000 ||
					strings.Contains(err.Error(), "private fixture data") {
					t.Fatalf("RPC = %v, want authentication error with private data omitted", err)
				}
			}
		})
	}
}

func TestClosedStdoutFailsEvenIfAdapterStaysAlive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := start(t, ctx, "closed-stdout", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	exchange, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	_, err := rt.Initialize(exchange)
	var process *acp.ProcessError
	if !errors.As(err, &process) {
		t.Fatalf("initialize = %v, want process error before exchange deadline", err)
	}
}

func TestInitializeRejectsMalformedNegotiationFields(t *testing.T) {
	for _, mode := range []string{
		"null-capabilities", "null-loadSession", "null-promptCapabilities", "null-sessionCapabilities",
		"null-mcpCapabilities", "null-auth-capability", "null-image-capability",
		"boolean-auth", "null-auth", "invalid-auth-entry",
		"missing-agent-name", "missing-agent-version", "null-agent-name", "null-agent-version", "nonstring-agent-version",
	} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rt := start(t, ctx, mode, acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
			_, err := rt.Initialize(ctx)
			var protocol *acp.ProtocolError
			if !errors.As(err, &protocol) || protocol.Method != "initialize" {
				t.Fatalf("initialize = %v, want protocol error", err)
			}
			if _, ok := rt.Capabilities(); ok {
				t.Fatal("malformed negotiation published capabilities")
			}
		})
	}
}

func TestInitializeDefaultsOmittedNegotiationFields(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := start(t, ctx, "omitted-negotiation", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	caps, err := rt.Initialize(ctx)
	if err != nil || caps.LoadSession || caps.ResumeSession || caps.Prompt != (acp.PromptCapabilities{}) ||
		len(caps.Advertised) != 0 || len(caps.AuthMethods) != 0 || caps.AgentInfo != (acp.AgentInfo{}) {
		t.Fatalf("initialize = %+v, %v, want omitted capability defaults", caps, err)
	}
}

func TestInitializeAcceptsNullAgentInfo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := start(t, ctx, "null-agent-info", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	caps, err := rt.Initialize(ctx)
	if err != nil || caps.AgentInfo != (acp.AgentInfo{}) {
		t.Fatalf("initialize = %+v, %v, want absent agent identity", caps, err)
	}
}

func TestPromptRejectsUnknownV1StopReason(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "invalid-stop")
	for range 2 {
		_, err := rt.Prompt(ctx, "hello")
		var protocol *acp.ProtocolError
		if !errors.As(err, &protocol) || protocol.Method != "session/prompt" {
			t.Fatalf("prompt = %v, want protocol error for invalid completion", err)
		}
	}
}

func TestPromptRejectsMalformedContentChunks(t *testing.T) {
	for _, tc := range []struct{ name, update string }{
		{"message-missing-content", `{"sessionUpdate":"agent_message_chunk"}`},
		{"thought-null-content", `{"sessionUpdate":"agent_thought_chunk","content":null}`},
		{"user-untyped-content", `{"sessionUpdate":"user_message_chunk","content":{"text":"hi"}}`},
		{"missing-text", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text"}}`},
		{"null-text", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":null}}`},
		{"nonstring-text", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":42}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rt := withSession(t, ctx, "stream-update")
			_, err := rt.Prompt(ctx, tc.update)
			var protocol *acp.ProtocolError
			if !errors.As(err, &protocol) || protocol.Method != "session/update" || !strings.Contains(protocol.Detail, "content") {
				t.Fatalf("prompt = %v, want a protocol error identifying content", err)
			}
			if event, ok := <-rt.Events(); ok {
				t.Fatalf("published malformed content chunk: %+v", event)
			}
		})
	}
}

func TestPromptPublishesEmptyTextChunk(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "stream-update")
	const update = `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":""}}`
	if result, err := rt.Prompt(ctx, update); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("prompt = %+v, %v, want end_turn", result, err)
	}
	select {
	case event := <-rt.Events():
		if string(event.Update) != update {
			t.Fatalf("empty text update changed: %s", event.Update)
		}
	default:
		t.Fatal("empty text update was not published")
	}
}

func TestPromptRejectsMalformedToolEvents(t *testing.T) {
	for _, tc := range []struct{ mode, field string }{
		{"tool-update-missing-id", "toolCallId"},
		{"tool-call-null-title", "title"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rt := withSession(t, ctx, tc.mode)
			_, err := rt.Prompt(ctx, "hello")
			var protocol *acp.ProtocolError
			if !errors.As(err, &protocol) || protocol.Method != "session/update" || !strings.Contains(protocol.Detail, tc.field) {
				t.Fatalf("prompt = %v, want a protocol error identifying %s", err, tc.field)
			}
			if event, ok := <-rt.Events(); ok {
				t.Fatalf("published malformed tool event: %+v", event)
			}
		})
	}
}

func TestPromptPreservesToolExtensionEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "tool-extension")
	if result, err := rt.Prompt(ctx, "hello"); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("prompt = %+v, %v, want end_turn", result, err)
	}
	select {
	case event := <-rt.Events():
		if event.Kind != "_fixture_tool" || string(event.Update) != `{"sessionUpdate":"_fixture_tool","toolCallId":42}` {
			t.Fatalf("extension event changed: %+v", event)
		}
	default:
		t.Fatal("extension event was dropped")
	}
}

func TestPromptRejectsUnboundedOrForeignUpdates(t *testing.T) {
	for _, scenario := range []struct{ mode, detail string }{
		{"oversize", "frame exceeds limit"},
		{"flood", "event buffer full"},
		{"wrong-session", "unexpected session"},
	} {
		t.Run(scenario.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rt := withSession(t, ctx, scenario.mode)
			_, err := rt.Prompt(ctx, "hello")
			var protocol *acp.ProtocolError
			if !errors.As(err, &protocol) || !strings.Contains(protocol.Detail, scenario.detail) {
				t.Fatalf("prompt = %v, want %s", err, scenario.detail)
			}
			for event := range rt.Events() {
				if event.SessionID == "foreign" {
					t.Fatalf("delivered foreign event: %+v", event)
				}
			}
		})
	}
}

func TestActivityObserverRejectsUnannouncedChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	rt := initialized(t, ctx, "unannounced-child", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake", ObserveActivity: true})
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := rt.Prompt(ctx, "hello")
	var protocol *acp.ProtocolError
	if !errors.As(err, &protocol) || !strings.Contains(protocol.Detail, "unexpected session") || rt.Activity().Subagents != 0 {
		t.Fatalf("unannounced child accepted: %v %+v", err, rt.Activity())
	}
}

func TestRepeatedCloseLetsIdleAdaptersExitAndReapsThem(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for range 3 {
		workspace := t.TempDir()
		rt := initialized(t, ctx, "process", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
		rt.Close()
		if _, err := os.Stat(filepath.Join(workspace, "closed")); err != nil {
			t.Fatalf("adapter did not observe stdin EOF: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(workspace, "pid"))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("adapter %d was not reaped: %v", pid, err)
		}
	}
}

func TestAdapterGroupStopsOnJobCancellationAndAdapterCrash(t *testing.T) {
	for _, mode := range []string{"tree", "tree-crash"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			workspace := t.TempDir()
			rt := initialized(t, ctx, mode, acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
			data, err := os.ReadFile(filepath.Join(workspace, "processes"))
			if err != nil {
				t.Fatal(err)
			}
			var adapter, descendant int
			if _, err := fmt.Sscanf(string(data), "%d %d", &adapter, &descendant); err != nil {
				t.Fatal(err)
			}
			if mode == "tree-crash" {
				var proc *acp.ProcessError
				if _, err := rt.NewSession(ctx); !errors.As(err, &proc) {
					t.Fatalf("new session after adapter crashed = %v", err)
				}
			} else {
				cancel()
			}
			deadline := time.After(3 * time.Second)
			select {
			case _, ok := <-rt.Events():
				if ok {
					t.Fatal("unexpected adapter update before shutdown")
				}
			case <-deadline:
				t.Fatal("adapter stream did not close")
			}
			rt.Close()
			if err := syscall.Kill(adapter, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("adapter %d was not reaped: %v", adapter, err)
			}
			for processRunning(descendant) {
				select {
				case <-deadline:
					t.Fatalf("adapter descendant %d survived", descendant)
				case <-time.After(5 * time.Millisecond):
				}
			}
		})
	}
}

func TestCloseReapsAdapterThatChangedProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	workspace := t.TempDir()
	rt := initialized(t, ctx, "moved-group", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
	raw, err := os.ReadFile(filepath.Join(workspace, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if processRunning(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	if group, err := syscall.Getpgid(pid); err != nil || group == pid {
		t.Fatalf("adapter process group = %d, %v, want a group other than %d", group, err, pid)
	}
	closed := make(chan struct{})
	go func() {
		rt.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("Close blocked after the adapter changed process groups")
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("adapter %d was not reaped: %v", pid, err)
	}
}

func TestExitedToolIsReapedWhileAdapterServesPrompts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("exercises the Linux child subreaper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	workspace := t.TempDir()
	rt := initialized(t, ctx, "normal", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Prompt(ctx, "launch-tool"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(workspace, "tool-pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("tool %d was not reaped during the session", pid)
		case <-ticker.C:
		}
	}
	if result, err := rt.Prompt(ctx, "hello"); err != nil || result.StopReason != "end_turn" {
		t.Fatalf("next prompt = %+v, %v, want end_turn", result, err)
	}
}

func TestCloseReapsToolInSeparateProcessGroup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("exercises the Linux child subreaper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	workspace := t.TempDir()
	rt := initialized(t, ctx, "tree-separate-group", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
	data, err := os.ReadFile(filepath.Join(workspace, "processes"))
	if err != nil {
		t.Fatal(err)
	}
	var adapter, tool int
	if _, err := fmt.Sscanf(string(data), "%d %d", &adapter, &tool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if processRunning(tool) {
			_ = syscall.Kill(tool, syscall.SIGKILL)
		}
	})
	if group, err := syscall.Getpgid(tool); err != nil || group != tool || group == adapter {
		t.Fatalf("tool process group = %d, %v, want separate group %d", group, err, tool)
	}
	rt.Close()
	if err := syscall.Kill(tool, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("tool %d was not terminated and reaped: %v", tool, err)
	}
}

func TestCloseReapsAdapterTreeAfterProcessManagerIsKilled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("exercises the Linux child subreaper")
	}
	t.Run("supervisor", func(t *testing.T) {
		checkAdapterTreeAfterProcessManagerExit(t, false)
	})
	t.Run("outer-reaper", func(t *testing.T) {
		checkAdapterTreeAfterProcessManagerExit(t, true)
	})
}

func checkAdapterTreeAfterProcessManagerExit(t *testing.T, killOuterReaper bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	workspace := t.TempDir()
	rt := initialized(t, ctx, "tree-busy", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatal(err)
	}
	prompt := make(chan error, 1)
	go func() {
		_, err := rt.Prompt(ctx, "wait")
		prompt <- err
	}()
	select {
	case event := <-rt.Events():
		if event.Kind != "tool_call" {
			t.Fatalf("waiting prompt event = %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("prompt did not start")
	}
	data, err := os.ReadFile(filepath.Join(workspace, "processes"))
	if err != nil {
		t.Fatal(err)
	}
	var adapter, tool int
	if _, err := fmt.Sscanf(string(data), "%d %d", &adapter, &tool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, pid := range []int{adapter, tool} {
			if processRunning(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	manager := processParent(t, adapter)
	if killOuterReaper {
		manager = processParent(t, manager)
	}
	if manager <= 1 || manager == os.Getpid() {
		t.Fatalf("expected a separate adapter process manager, found PID %d", manager)
	}
	if err := syscall.Kill(manager, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-prompt:
		var process *acp.ProcessError
		if !errors.As(err, &process) {
			t.Fatalf("prompt after supervisor exit = %v, want process error", err)
		}
	case <-ctx.Done():
		t.Fatal("prompt did not report supervisor exit")
	}
	rt.Close()
	for _, pid := range []int{adapter, tool} {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("process %d was not terminated and reaped by Close: %v", pid, err)
		}
	}
}

func processParent(t *testing.T, pid int) int {
	t.Helper()
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	end := strings.LastIndex(string(stat), ") ")
	if end < 0 {
		t.Fatal("missing process status")
	}
	var state string
	var parent int
	if _, err := fmt.Sscanf(string(stat[end+2:]), "%s %d", &state, &parent); err != nil {
		t.Fatal(err)
	}
	return parent
}

func TestAdapterTreeStopsWhenHostIsKilled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("exercises the Linux child subreaper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	workspace := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host := exec.CommandContext(ctx, exe, "-test.run=^TestACPHostProcess$", "--", workspace)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = host.Process.Kill()
		_ = host.Wait()
	})
	for {
		_, err := os.Stat(filepath.Join(workspace, "ready"))
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("helper host did not reach an active prompt")
		case <-time.After(5 * time.Millisecond):
		}
	}
	data, err := os.ReadFile(filepath.Join(workspace, "processes"))
	if err != nil {
		t.Fatal(err)
	}
	var adapter, descendant int
	if _, err := fmt.Sscanf(string(data), "%d %d", &adapter, &descendant); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, pid := range []int{adapter, descendant} {
			if processRunning(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	if !processRunning(adapter) || !processRunning(descendant) {
		t.Fatal("adapter and descendant must be alive before killing the host")
	}
	if group, err := syscall.Getpgid(descendant); err != nil || group != descendant {
		t.Fatalf("tool process group = %d, %v, want separate group %d", group, err, descendant)
	}
	if err := host.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := host.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("helper host = %v, want SIGKILL", err)
	}
	deadline := time.After(3 * time.Second)
	for processRunning(adapter) || processRunning(descendant) {
		select {
		case <-deadline:
			t.Fatal("busy adapter or descendant survived abrupt host exit")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestACPHostProcess(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	workspace := os.Args[3]
	rt := initialized(t, ctx, "tree-busy", acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
	if _, err := rt.NewSession(ctx); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = rt.Prompt(ctx, "wait") }()
	select {
	case event := <-rt.Events():
		if event.Kind != "tool_call" {
			t.Fatalf("waiting prompt event = %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("prompt did not start")
	}
	if err := os.WriteFile(filepath.Join(workspace, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
}

func processRunning(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	// A zombie has exited but may still be awaiting reaping by the init process.
	_, status, _ := strings.Cut(string(data), ") ")
	return !strings.HasPrefix(status, "Z ")
}

func TestPromptReportsBrokenPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "broken-pipe")
	select {
	case <-rt.Events():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err := rt.Prompt(ctx, "hello")
	var proc *acp.ProcessError
	if !errors.As(err, &proc) || !errors.Is(err, syscall.EPIPE) {
		t.Fatalf("prompt = %v, want broken pipe", err)
	}
}

func TestPromptReportsBrokenPipeAndAdapterCrash(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := withSession(t, ctx, "crash-during-write")
	_, err := rt.Prompt(ctx, strings.Repeat("x", 512<<10))
	var proc *acp.ProcessError
	var exit *exec.ExitError
	if !errors.As(err, &proc) || !errors.Is(err, syscall.EPIPE) ||
		!errors.As(err, &exit) || exit.ExitCode() != 19 {
		t.Fatalf("prompt = %v (cause %v), want broken pipe and exit code 19", err, errors.Unwrap(err))
	}
}

func TestConcurrentRuntimesKeepSessionsIsolated(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := acp.Config{Workspace: t.TempDir(), JobID: "job-a", AgentID: "fake"}
	b := acp.Config{Workspace: t.TempDir(), JobID: "job-b", AgentID: "fake"}
	first, second := initialized(t, ctx, "normal", a), initialized(t, ctx, "normal", b)
	aSession, err := first.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []acp.Session{
		aSession,
		{ID: aSession.ID, Workspace: b.Workspace, JobID: a.JobID, AgentID: b.AgentID},
		{ID: aSession.ID, Workspace: a.Workspace, JobID: b.JobID, AgentID: b.AgentID},
		{ID: aSession.ID, Workspace: b.Workspace, JobID: b.JobID, AgentID: "another adapter"},
	} {
		if err := second.LoadSession(ctx, record); !errors.Is(err, acp.ErrSessionScope) {
			t.Fatalf("foreign load = %v, want session scope error", err)
		}
	}
	bSession, err := second.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for _, target := range []struct {
		rt      *acp.AgentRuntime
		session acp.Session
	}{{first, aSession}, {second, bSession}} {
		go func() {
			if _, err := target.rt.Prompt(ctx, "hello"); err != nil {
				done <- err
				return
			}
			for range 3 {
				if event := <-target.rt.Events(); event.SessionID != target.session.ID {
					done <- fmt.Errorf("event for %q arrived in %q", event.SessionID, target.session.ID)
					return
				}
			}
			done <- nil
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewSessionDeliversEarlyUpdatesAfterMatchingSessionID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := initialized(t, ctx, "early-update", acp.Config{Workspace: t.TempDir(), JobID: "job", AgentID: "fake"})
	session, err := rt.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-rt.Events():
		if event.SessionID != session.ID || event.Kind != "available_commands_update" {
			t.Fatalf("early update = %+v", event)
		}
	default:
		t.Fatal("missing early session update")
	}
}
