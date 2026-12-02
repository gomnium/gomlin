package main

import (
	"context"
	"encoding/json"
	"flag"
	"github.com/gomnium/gomlin/internal/filelock"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The launcher re-execs itself with --foreground. Route both processes
// through the real CLI when a test invokes the binary as gomlin-server.
func TestMain(m *testing.M) {
	if os.Getenv("GOMLIN_TEST_SERVER_CLI") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func serverTestConfig(t *testing.T, dir, listen string) (string, string) {
	t.Helper()
	token := filepath.Join(dir, "operator")
	file := filepath.Join(dir, "server.json")
	raw, err := os.ReadFile("../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err = json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	config["listen"] = listen
	config["state_dir"] = dir
	config["api_token_file"] = token
	config["gitlab"].(map[string]any)["token_file"] = filepath.Join(dir, "gitlab-token")
	for name, entry := range config["skills"].(map[string]any) {
		entry.(map[string]any)["path"] = filepath.Join(dir, "skills", name, "SKILL.md")
	}
	bytes, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	return file, token
}

func TestDetachedCLIFailure(t *testing.T) {
	dir := t.TempDir()
	file, token := serverTestConfig(t, dir, "127.0.0.1:0")
	if err := os.WriteFile(token, []byte(strings.Repeat("a", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-d", "--config", file)
	cmd.Env = append(os.Environ(), "GOMLIN_TEST_SERVER_CLI=1", "GORACE=atexit_sleep_ms=0")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), filepath.Join(dir, "gitlab-token")) ||
		strings.Contains(string(out), "server ready at") {
		t.Fatalf("detached launch with missing provider credential: %v, %s", err, out)
	}
}

func TestServerStartupModes(t *testing.T) {
	secret := strings.Repeat("a", 32)
	var reached atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/status" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("incorrect readiness probe")
		}
		reached.Store(true)
		_, _ = w.Write([]byte(`{"version":"fixture"}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	file, token := serverTestConfig(t, dir, strings.TrimPrefix(srv.URL, "http://"))
	testRun := func(tc string, want string, args ...string) {
		t.Helper()
		old, oldArgs := flag.CommandLine, os.Args
		defer func() { flag.CommandLine = old; os.Args = oldArgs }()
		flag.CommandLine = flag.NewFlagSet("gomlin-server", flag.ContinueOnError)
		os.Args = append([]string{"gomlin-server"}, args...)
		err := run()
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", tc, err)
		}
	}
	testRun("version", "", "--version")
	testRun("check requires no credentials", "", "--config", file, "--check-config")
	if err := os.WriteFile(token, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	testRun("short token", "32 characters", "--config", file, "-d")
	if err := os.WriteFile(token, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	testRun("attach to existing server", "", "--config", file, "-d")
	if !reached.Load() {
		t.Fatal("skipped authenticated readiness probe")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "server.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = filelock.Try(lock); err != nil {
		t.Fatal(err)
	}
	testRun("prevent duplicate foreground process", "another server owns", "--foreground", "--config", file)
}
