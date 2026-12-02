package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// CodexNetwork supplies a process-local permission profile to codex-acp.
// The adapter lists profiles at startup, before merging CODEX_CONFIG into
// its thread configuration. Keep its native account and managed policy.
func CodexNetwork(ctx context.Context, launchDir, cacheDir string, command, privateModules, secrets []string) (string, []string, error) {
	codex, err := exec.LookPath("codex")
	if err != nil || !filepath.IsAbs(codex) {
		return "", nil, fmt.Errorf("developer network access requires codex on the service user's absolute PATH")
	}
	fs := map[string]string{":root": "deny", ":minimal": "read"}
	grant := func(path, mode string) {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil && filepath.IsAbs(resolved) {
			fs[resolved] = mode
			fs[filepath.Clean(path)] = mode
		}
	}
	for _, path := range append([]string{codex, "/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf", "/etc/ssl/certs", "/usr/share/ca-certificates"}, command...) {
		if filepath.IsAbs(path) {
			grant(path, "read")
		}
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		serviceHome, err := os.UserHomeDir()
		if err != nil {
			return "", nil, err
		}
		home = filepath.Join(serviceHome, ".codex")
	}
	// Standalone installations launch the sandbox helper from their release tree.
	grant(filepath.Join(home, "packages", "standalone", "releases"), "read")
	var env []string
	if goBin, err := exec.LookPath("go"); err == nil && filepath.IsAbs(goBin) {
		cmd := exec.CommandContext(ctx, goBin, "env", "GOROOT")
		cmd.Dir = "/"
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOTOOLCHAIN=local")
		out, err := cmd.Output()
		if err != nil {
			return "", nil, fmt.Errorf("locate service Go toolchain: %w", err)
		}
		root := strings.TrimSpace(string(out))
		if !filepath.IsAbs(root) || root == "/" {
			return "", nil, fmt.Errorf("invalid GOROOT from service Go toolchain")
		}
		if err := os.MkdirAll(cacheDir, 0700); err != nil {
			return "", nil, err
		}
		grant(goBin, "read")
		grant(root, "read")
		grant(cacheDir, "write")
		env = append(env, "GOPATH="+filepath.Join(cacheDir, "go"),
			"GOCACHE="+filepath.Join(cacheDir, "build"), "GOMODCACHE="+filepath.Join(cacheDir, "modules"), "GOENV=off")
		if len(privateModules) > 0 {
			// Exact private module paths must also bypass the public checksum database.
			for _, key := range []string{"GOPRIVATE", "GONOPROXY", "GONOSUMDB"} {
				existing := os.Getenv(key)
				if existing == "" {
					existing = os.Getenv("GOPRIVATE")
				}
				value := strings.Join(privateModules, ",")
				if existing != "" {
					value = existing + "," + value
				}
				env = append(env, key+"="+value)
			}
		}
	}
	for _, path := range append([]string{filepath.Join(home, "auth.json")}, secrets...) {
		if filepath.IsAbs(path) {
			fs[path] = "deny"
			grant(path, "deny")
		}
	}
	name := filepath.Base(launchDir)
	// JSON strings are valid TOML basic strings for these filesystem paths.
	tomlString := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	var rules []string
	for path, mode := range fs {
		rules = append(rules, tomlString(path)+"="+tomlString(mode))
	}
	sort.Strings(rules)
	profile := `{extends=":workspace",filesystem={` + strings.Join(rules, ",") +
		`},network={enabled=true,allow_local_binding=true,domains={"*"="allow","127.0.0.1"="allow"}}}`
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	// CODEX_PATH is the adapter's executable hook. Preserve its argv exactly.
	// The server still speaks ACP exclusively. The launcher owns no credentials.
	launcher := filepath.Join(launchDir, "codex")
	script := "#!/bin/sh\nexec " + quote(codex) + " -c " +
		quote("default_permissions="+tomlString(name)) + " -c " +
		quote("permissions."+name+"="+profile) + " \"$@\"\n"
	if err := os.WriteFile(launcher, []byte(script), 0700); err != nil {
		return "", nil, err
	}
	return name, append(env, "CODEX_PATH="+launcher), nil
}
