//go:build unix

package acp

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDeveloperNetworkLaunchUsesProcessLocalPolicy(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin with ' quotes")
	home := filepath.Join(root, "account")
	for _, dir := range []string{bin, home} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(home, "config.toml")
	const personal = "model = \"personal\"\n"
	if err := os.WriteFile(config, []byte(personal), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", home)
	launch, err := os.MkdirTemp(root, "gomlin-dev-")
	if err != nil {
		t.Fatal(err)
	}
	name, env, err := CodexNetwork(t.Context(), launch, filepath.Join(root, "cache"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(launch, "codex")
	if !slices.Contains(env, "CODEX_PATH="+launcher) {
		t.Fatal("missing session launcher")
	}
	out, err := exec.Command(launcher, "app-server", "--example").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(args) != 6 || args[0] != "-c" || args[1] != "default_permissions=\""+name+"\"" ||
		args[2] != "-c" || !strings.HasPrefix(args[3], "permissions."+name+"=") ||
		!strings.Contains(args[3], `":root"="deny"`) || !strings.Contains(args[3], "network={enabled=true") ||
		args[4] != "app-server" || args[5] != "--example" {
		t.Fatalf("wrong startup arguments: %q", args)
	}
	// A second launch uses only the configured mirror for private Go traffic.
	goBin := filepath.Join(bin, "go")
	if err := os.WriteFile(goBin, []byte("#!/bin/sh\nprintf '%s\\n' \"$FAKE_ROOT\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ROOT", bin)
	t.Setenv("GOPRIVATE", "existing.test/module")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GONOSUMDB", "")
	cache := filepath.Join(root, "other-project-cache")
	_, secondEnv, err := CodexNetwork(t.Context(), launch, cache, nil, []string{"private.test/team/lib"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"GOMODCACHE=" + filepath.Join(cache, "modules"), "GOCACHE=" + filepath.Join(cache, "build"),
		"GOPRIVATE=existing.test/module,private.test/team/lib", "GONOSUMDB=existing.test/module,private.test/team/lib"} {
		if !slices.Contains(secondEnv, entry) {
			t.Fatalf("missing session environment %q", entry)
		}
	}
	if b, err := os.ReadFile(config); err != nil || string(b) != personal {
		t.Fatal("personal config changed")
	}
}
