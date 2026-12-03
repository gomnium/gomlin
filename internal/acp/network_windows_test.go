package acp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The copied test executable stands in for Codex and reports the argv it saw.
func init() {
	if os.Getenv("GOMLIN_TEST_CODEX_ARGV") == "1" && strings.EqualFold(filepath.Base(os.Args[0]), codexBinary) {
		_ = json.NewEncoder(os.Stdout).Encode(os.Args[1:])
		os.Exit(0)
	}
}

func TestWindowsDeveloperNetworkLauncher(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin with spaces & operators")
	launch := filepath.Join(root, "gomlin-dev-example")
	for _, dir := range []string{bin, launch} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Link(self, filepath.Join(bin, codexBinary)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GOMLIN_TEST_CODEX_ARGV", "1")
	t.Setenv("CODEX_HOME", filepath.Join(root, "account"))
	name, env, err := CodexNetwork(t.Context(), launch, filepath.Join(root, "cache"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(launch, launcherName)
	if !slices.Contains(env, "CODEX_PATH="+launcher) {
		t.Fatal("missing executable launcher", env)
	}
	tail := []string{"app-server", `one "two" & three %PATH%`, "ends in \\", ""}
	raw, err := exec.Command(launcher, tail...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	if len(args) != 4+len(tail) || args[0] != "-c" || args[1] != "default_permissions=\""+name+"\"" ||
		args[2] != "-c" || !strings.HasPrefix(args[3], "permissions."+name+"=") ||
		!strings.Contains(args[3], `":root"="deny"`) || !slices.Equal(args[4:], tail) {
		t.Fatalf("incorrect forwarded arguments: %q", args)
	}
}

func TestWindowsAdapterEnvironment(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Binary: exe, Kind: "developer"}
	env, err := p.Prepare([]string{"Path=somewhere", "SystemRoot=C:\\Windows", "TEMP=temporary", "APPDATA=service", "GITHUB_TOKEN=secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"Path=somewhere", "SystemRoot=C:\\Windows", "TEMP=temporary", "APPDATA=service", "GIT_CONFIG_GLOBAL=" + os.DevNull} {
		if !slices.Contains(env, entry) {
			t.Fatalf("missing %q in %v", entry, env)
		}
	}
	if slices.Contains(env, "GITHUB_TOKEN=secret") {
		t.Fatal("forwarded unrelated token")
	}
}
