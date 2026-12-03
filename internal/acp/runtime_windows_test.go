package acp_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/acp"
	"golang.org/x/sys/windows"
)

func setTestProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// The moved-group fixture only applies to Unix process groups.
func joinTestParentGroup() error { return windows.ERROR_NOT_SUPPORTED }

// Keep process handles open to check the actual adapter and its first child,
// including when Windows has already recycled either PID.
func trackAdapterTree(t *testing.T, workspace string) []windows.Handle {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workspace, "processes"))
	if err != nil {
		t.Fatal(err)
	}
	var pids [2]int
	if _, err := fmt.Sscanf(string(data), "%d %d", &pids[0], &pids[1]); err != nil {
		t.Fatal(err)
	}
	var handles []windows.Handle
	for _, pid := range pids {
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if state, _ := windows.WaitForSingleObject(h, 0); state == uint32(windows.WAIT_TIMEOUT) {
				_ = windows.TerminateProcess(h, 1)
			}
			_ = windows.CloseHandle(h)
		})
		handles = append(handles, h)
	}
	return handles
}

func assertAdapterTreeStopped(t *testing.T, handles []windows.Handle) {
	t.Helper()
	for _, h := range handles {
		status, err := windows.WaitForSingleObject(h, 5000)
		if err != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatalf("adapter or descendant survived: wait status %d, %v", status, err)
		}
	}
}

func TestWindowsAdapterStopsDescendants(t *testing.T) {
	for _, mode := range []string{"tree", "tree-crash"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			workspace := t.TempDir()
			rt := initialized(t, ctx, mode, acp.Config{Workspace: workspace, JobID: "job", AgentID: "fake"})
			handles := trackAdapterTree(t, workspace)
			if mode == "tree-crash" {
				if _, err := rt.NewSession(ctx); err == nil {
					t.Fatal("crashed adapter reported success")
				}
			} else {
				cancel()
			}
			assertAdapterTreeStopped(t, handles)
		})
	}
}

func TestWindowsAdapterTreeStopsAfterHostExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	workspace := t.TempDir()
	host := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestACPHostProcess$", "--", workspace)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Process.Kill(); _ = host.Wait() })
	for {
		if _, err := os.Stat(filepath.Join(workspace, "ready")); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("ACP helper host did not become ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	handles := trackAdapterTree(t, workspace)
	if err := host.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	assertAdapterTreeStopped(t, handles)
}
