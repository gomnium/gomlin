package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/protocol"
)

// A detached Windows process has no console to receive a graceful control event.
// Terminating it also exercises the state lock's release on process exit.
func stopFixture(cmd *exec.Cmd) error {
	if runtime.GOOS == "windows" {
		if err := cmd.Process.Kill(); err != nil {
			return err
		}
		err := cmd.Wait()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil
		}
		return err
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	return cmd.Wait()
}

// Use the same foreground service fixture as the restart test. The detached
// launcher communicates with it through the production readiness pipe.
func TestDetachedStartup(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	launch := func() (*exec.Cmd, string, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestForegroundLifecycle$")
		cmd.Env = append(os.Environ(), "GOMLIN_TEST_FOREGROUND_DIR="+dir, "GORACE=atexit_sleep_ms=0")
		address, err := startDetached(cmd, dir, "fixture-operator-token")
		return cmd, address, err
	}

	tokenPath := filepath.Join(dir, "gitlab-token")
	failed, address, err := launch()
	if address != "" || err == nil || !strings.Contains(err.Error(), tokenPath) {
		t.Fatalf("expected missing credential from preflight, got address %q and error %v", address, err)
	}
	if failed.ProcessState == nil || failed.ProcessState.Success() {
		t.Fatal("failed child was not reaped with an error")
	}
	if err := os.WriteFile(tokenPath, []byte("fixture-forge-token"), 0600); err != nil {
		t.Fatal(err)
	}
	child, address, err := launch()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stopFixture(child); err != nil {
			t.Errorf("detached service shutdown: %v", err)
		}
	}()
	api, err := client.New("http://"+address, "fixture-operator-token")
	if err != nil {
		t.Fatal(err)
	}
	var info buildinfo.Info
	if err := api.JSON(ctx, "GET", "status", nil, &info); err != nil || info.Version == "" {
		t.Fatalf("ready address %q failed its first authenticated request: %+v, %v", address, info, err)
	}
}

func TestDetachedRejectsUnreachableAPI(t *testing.T) {
	// Simulate a child that reports readiness and exits before serving HTTP.
	if os.Getenv("GOMLIN_TEST_UNREACHABLE_API") == "1" {
		pipe, err := startupPipe()
		if err != nil || pipe == nil {
			t.Fatalf("missing startup pipe: %v", err)
		}
		fmt.Fprintln(pipe, "READY 127.0.0.1:0")
		pipe.Close()
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDetachedRejectsUnreachableAPI$")
	cmd.Env = append(os.Environ(), "GOMLIN_TEST_UNREACHABLE_API=1")
	dir := t.TempDir()
	address, err := startDetached(cmd, dir, "fixture-operator-token")
	if address != "" || err == nil || !strings.Contains(err.Error(), "failed its startup check") ||
		!strings.Contains(err.Error(), filepath.Join(dir, "server.log")) || cmd.ProcessState == nil {
		t.Fatalf("unexpected startup result: address %q, error %v, child %v", address, err, cmd.ProcessState)
	}
}

// Exercise the signal handler only in the child. The parent owns the fixture
// directory across restarts and communicates through the same API as the TUI.
func TestForegroundLifecycle(t *testing.T) {
	const operator = "fixture-operator-token"
	if dir := os.Getenv("GOMLIN_TEST_FOREGROUND_DIR"); dir != "" {
		forge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("PRIVATE-TOKEN") != "fixture-forge-token" {
				http.Error(w, "unauthorized", 401)
				return
			}
			switch r.URL.Path {
			case "/api/v4/user":
				fmt.Fprint(w, `{"id":1}`)
			case "/api/v4/projects":
				fmt.Fprint(w, "[]")
			default:
				http.NotFound(w, r)
			}
		}))
		defer forge.Close()
		http.DefaultTransport = forge.Client().Transport
		cfg := config.Config{StateDir: dir, Listen: "127.0.0.1:0", MaxTickets: 2, MaxRunners: 2, PollSeconds: 30}
		cfg.GitLab.TokenFile = filepath.Join(dir, "gitlab-token")
		cfg.GitLab.URL = forge.URL
		cfg.GitLab.Group = "fixture"
		if err := service(cfg, operator, ""); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gitlab-token"), []byte("fixture-forge-token"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	row := model.Run{TicketKey: "2/4", ProjectID: 2, IssueID: 4, Title: "Previous run", Status: "merged"}
	if err = row.Create(t.Context(), store.Client); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	for range 2 {
		func() {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestForegroundLifecycle$")
			cmd.Env = append(os.Environ(), "GOMLIN_TEST_FOREGROUND_DIR="+dir, "GORACE=atexit_sleep_ms=0")
			stream, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var diagnostic bytes.Buffer
			cmd.Stderr = &diagnostic
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				if !waited {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			line, err := bufio.NewReader(stream).ReadString('\n')
			_, address, ready := strings.Cut(strings.TrimSpace(line), " ready at ")
			if err != nil || !ready {
				t.Fatalf("startup %q: %v", line, err)
			}
			api, err := client.New("http://"+address, operator)
			if err != nil {
				t.Fatal(err)
			}
			var view protocol.Overview
			if err = api.JSON(ctx, "GET", "overview", nil, &view); err != nil || view.MaxRunners != 2 || len(view.Jobs) != 1 || view.Jobs[0].Status != "merged" || view.Jobs[0].Issue != 4 {
				t.Fatalf("restarted overview %+v: %v", view, err)
			}
			err = stopFixture(cmd)
			waited = cmd.ProcessState != nil
			if err != nil {
				t.Fatalf("shutdown: %v, %s", err, diagnostic.String())
			}
		}()
	}
}
