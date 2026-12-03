//go:build unix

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

func setTestProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func joinTestParentGroup() error {
	group, err := syscall.Getpgid(os.Getppid())
	if err != nil {
		return err
	}
	return syscall.Setpgid(0, group)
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

func processRunning(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	// A zombie has exited but may still be awaiting reaping by the init process.
	_, status, _ := strings.Cut(string(data), ") ")
	return !strings.HasPrefix(status, "Z ")
}
