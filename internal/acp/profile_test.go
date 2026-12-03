package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestACPServiceUserLogin(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			p := Profile{Kind: "developer", Binary: "adapter", Provider: provider, Auth: "cli"}
			if _, err := p.Prepare(nil); err == nil {
				t.Fatal("accepted missing adapter")
			}
			name := "adapter"
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			if err := os.WriteFile(filepath.Join(bin, name), nil, 0700); err != nil {
				t.Fatal(err)
			}
			env, err := p.Prepare([]string{"HOME=/service", "OPENAI_API_KEY=sample-api-key", "CI_JOB_TOKEN=private"})
			if err != nil || !slices.Contains(env, "HOME=/service") || slices.ContainsFunc(env, func(s string) bool {
				return strings.Contains(s, "sample-api-key") || strings.HasPrefix(s, "CI_JOB_TOKEN=")
			}) {
				t.Fatalf("invalid adapter environment: %v", err)
			}
			rt := &AgentRuntime{transport: &transport{life: context.Background(), authReady: make(chan struct{})}}
			caps := Capabilities{Advertised: json.RawMessage(`{"_meta":{"authStatus":{}}}`)}
			for _, kind := range []string{"none", "api_key", "account", "gateway"} {
				err := rt.handleAdapterMessage(message{Method: "_auth/status_update", Params: json.RawMessage(`{"authStatus":{"kind":"` + kind + `"}}`)})
				if err != nil {
					t.Fatal(err)
				}
				if err := p.checkAccount(t.Context(), rt, caps); (err == nil) != (kind == "account") {
					t.Fatalf("unexpected account result for %s: %v", kind, err)
				}
			}
			if err := p.checkAccount(t.Context(), rt, Capabilities{}); err == nil {
				t.Fatal("accepted unverifiable login")
			}
			if e := p.AuthFailure(Capabilities{AuthMethods: json.RawMessage(`[{"id":"api-key","name":"Key"}]`)}, &RPCError{Code: -32000, Message: "secret detail"}); !strings.Contains(e.Error(), "unsupported_auth") || strings.Contains(e.Error(), "secret detail") {
				t.Fatal(e)
			}
			if e := p.Failure(&RPCError{Code: -32603, Data: json.RawMessage(`{"errorKind":"rate_limit"}`)}); !strings.Contains(e.Error(), "rate_limited") {
				t.Fatal(e)
			}
		})
	}
}

func TestNamedPermissionProfileOnlyForCodexDevelopers(t *testing.T) {
	p := Profile{Kind: "developer", Provider: "openai", PermissionProfile: "gomlin-dev"}
	if got := p.sessionMode(); got != "permission-profile:gomlin-dev" || p.checkMode() != nil {
		t.Fatalf("developer permissions: %q", got)
	}
	for _, role := range []string{"reviewer", "planner", "worker"} {
		p.Kind = role
		if got := p.sessionMode(); got != "read-only" {
			t.Fatalf("%s inherited developer permissions: %q", role, got)
		}
	}
}
