package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func ValidateOptions(backend, auth string, env map[string]string) error {
	if (auth != "" || len(env) > 0) && backend != "acp" {
		return errors.New("auth and environment require an ACP harness")
	}
	if auth != "" && auth != "cli" {
		return errors.New("ACP only supports existing CLI authentication")
	}
	for k, v := range env {
		switch k {
		case "CODEX_HOME", "CLAUDE_CONFIG_DIR":
			if !filepath.IsAbs(v) {
				return errors.New("ACP login directory must be absolute")
			}
		case "LANG", "LC_ALL", "TZ":
		default:
			return errors.New("unsupported ACP environment setting; credentials and billing overrides are not accepted")
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("invalid ACP environment value")
		}
	}
	return nil
}

// Profile contains only operator-selected transport settings. Credentials stay with the service account.
type Profile struct {
	PermissionProfile                               string
	Auth                                            string
	Environment                                     map[string]string
	ID, Provider, Binary, Model, Mode, Effort, Kind string
	Args                                            []string
}
type SetupError struct {
	Class string `json:"class"`
	Hint  string `json:"message"`
}

func (e *SetupError) Error() string { return e.Class + ": " + e.Hint }

func (p Profile) loginHint() string {
	switch p.Provider {
	case "openai":
		return "run codex login as the Gomlin service user"
	case "anthropic":
		return "run claude auth login as the Gomlin service user"
	}
	return "authenticate the installed adapter as the Gomlin service user"
}
func (p Profile) Failure(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var process *ProcessError
	if errors.As(err, &process) {
		return &SetupError{"adapter_process", process.Error()}
	}
	var protocol *ProtocolError
	if errors.As(err, &protocol) {
		return &SetupError{"acp_protocol", protocol.Error()}
	}
	var capability *CapabilityError
	if errors.As(err, &capability) {
		return &SetupError{"unsupported_settings", capability.Error()}
	}
	var rpc *RPCError
	if errors.As(err, &rpc) {
		switch rpc.Code {
		case -32000:
			return &SetupError{"auth_rejected", p.loginHint()}
		case 429:
			return &SetupError{"rate_limited", "the adapter rate limit was reached; retry explicitly later"}
		}
		// Some v1 agents supply an HTTP status on provider failures.
		var detail struct {
			Status     int    `json:"status"`
			StatusCode int    `json:"statusCode"`
			ErrorKind  string `json:"errorKind"`
		}
		_ = json.Unmarshal(rpc.Data, &detail)
		if detail.Status == 429 || detail.StatusCode == 429 || detail.ErrorKind == "rate_limit" {
			return &SetupError{"rate_limited", "retry after the adapter rate limit resets"}
		}
		if detail.Status == 401 || detail.StatusCode == 401 || detail.ErrorKind == "authentication_failed" {
			return &SetupError{"auth_rejected", p.loginHint()}
		}
	}
	return err
}

// Prepare the adapter environment. The adapter reports its login on the ACP connection.
func (p Profile) Prepare(source []string) ([]string, error) {
	if err := ValidateOptions("acp", p.Auth, p.Environment); err != nil {
		return nil, err
	}
	if err := p.checkMode(); err != nil {
		return nil, err
	}
	adapter, err := exec.LookPath(p.Binary)
	if err != nil {
		return nil, &SetupError{"executable_missing", "install the configured ACP adapter in the service user's PATH"}
	}
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(adapter)) {
		case ".cmd", ".bat", ".ps1":
			return nil, &SetupError{"unsupported_settings", "set the ACP command to the adapter executable or to its interpreter and script, such as node.exe followed by the adapter's JavaScript entry point"}
		}
	}
	var env []string
	for _, entry := range source {
		key, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		if _, override := p.Environment[key]; override {
			continue
		}
		if runtime.GOOS == "windows" {
			switch key {
			case "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "HOMEDRIVE", "HOMEPATH", "SYSTEMDRIVE", "PROCESSOR_ARCHITECTURE", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA":
				env = append(env, entry)
				continue
			}
		}
		switch key {
		case "HOME", "PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "TERM", "TZ", "TMPDIR", "GOTMPDIR", "GOPATH", "GOCACHE", "GOMODCACHE", "GOPRIVATE", "GONOSUMDB", "GONOPROXY", "GOROOT", "GOTOOLCHAIN", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "SSL_CERT_FILE", "SSL_CERT_DIR":
			env = append(env, entry)
		}
	}
	env = append(env, "SSH_ASKPASS=/bin/false", "GIT_ASKPASS=/bin/false", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	for k, v := range p.Environment {
		env = append(env, k+"="+v)
	}
	// Some Node adapters locate a standalone installation through this hint.
	// The adapter owns the provider process and its authentication.
	var key, binary string
	switch p.Provider {
	case "openai":
		key, binary = "CODEX_PATH", codexBinary
	case "anthropic":
		key, binary = "CLAUDE_CODE_EXECUTABLE", "claude"
	}
	if binary != "" {
		if path, err := exec.LookPath(binary); err == nil {
			env = append(env, key+"="+path)
		}
	}
	return env, nil
}

func (p Profile) checkAccount(ctx context.Context, r *AgentRuntime, caps Capabilities) error {
	if p.Provider != "openai" && p.Provider != "anthropic" {
		return nil
	}
	var advertised struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(caps.Advertised, &advertised)
	if _, ok := advertised.Meta["authStatus"]; !ok {
		return &SetupError{"unsupported_auth", "install an ACP adapter that reports account login via authStatus"}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.life.Done():
		return context.Cause(r.life)
	case <-r.authReady:
	}
	r.mu.Lock()
	kind := r.authKind
	r.mu.Unlock()
	switch kind {
	case "account":
		return nil
	case "none":
		return &SetupError{"auth_missing", p.loginHint()}
	default:
		return &SetupError{"unsupported_auth", "the ACP adapter requires an account login: " + p.loginHint()}
	}
}

func (p Profile) sessionMode() string {
	if p.Kind != "developer" {
		if p.Provider == "anthropic" {
			return "plan"
		}
		return "read-only"
	}
	if p.Provider == "openai" && p.PermissionProfile != "" {
		return "permission-profile:" + p.PermissionProfile
	}
	if p.Mode != "" && p.Mode != "default" {
		return p.Mode
	}
	switch p.Provider {
	case "openai":
		return "workspace-write"
	case "anthropic":
		return "default"
	}
	return ""
}
func (p Profile) checkMode() error {
	mode := p.sessionMode()
	if p.Kind != "developer" && p.Mode != "" && p.Mode != "default" && p.Mode != mode {
		return &SetupError{"unsupported_settings", "a read-only role requires " + mode}
	}
	named := p.Provider == "openai" && p.Kind == "developer" && p.PermissionProfile != "" && mode == "permission-profile:"+p.PermissionProfile
	if p.Provider == "openai" && !named && mode != "workspace-write" && mode != "read-only" || p.Provider == "anthropic" && mode != "default" && mode != "plan" {
		return &SetupError{"unsupported_settings", "select an approval-preserving mode supported by this provider"}
	}
	switch mode {
	case "agent-full-access", "full-access", "bypassPermissions", "dontAsk":
		return &SetupError{"unsupported_settings", "unattended permission bypass modes are disabled"}
	}
	return nil
}

func (p Profile) Select(ctx context.Context, r *AgentRuntime) (string, error) {
	if err := p.checkMode(); err != nil {
		return "", err
	}
	caps, _ := r.Capabilities()
	if err := p.checkAccount(ctx, r, caps); err != nil {
		return "", err
	}
	model, err := r.Configure(ctx, p.sessionMode(), p.Model, p.Effort)
	if err != nil {
		var setup *SetupError
		classified := p.Failure(err)
		if errors.As(classified, &setup) || ctx.Err() != nil {
			return "", classified
		}
		return "", &SetupError{"unsupported_settings", fmt.Sprint(err)}
	}
	return model, nil
}

// AuthFailure distinguishes adapters that only advertise key-based authentication.
func (p Profile) AuthFailure(c Capabilities, err error) error {
	var rpc *RPCError
	if errors.As(err, &rpc) && rpc.Code == -32000 {
		var methods []struct{ ID string }
		if json.Unmarshal(c.AuthMethods, &methods) == nil && len(methods) > 0 {
			onlyKeys := true
			for _, m := range methods {
				switch strings.ToLower(m.ID) {
				case "api-key", "api_key", "openai-api-key", "anthropic-api-key":
				default:
					onlyKeys = false
				}
			}
			if onlyKeys {
				return &SetupError{"unsupported_auth", "adapter requests API-key authentication; CLI login is required"}
			}
		}
	}
	return p.Failure(err)
}
