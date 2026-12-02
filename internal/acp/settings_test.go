package acp_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/acp"
)

type settingsFixture struct {
	session, adapter, mode, model, effort string
}

func newSettingsFixture(session, adapter string) *settingsFixture {
	return &settingsFixture{session, adapter, "ask", "small", "low"}
}

func (f *settingsFixture) advertised() map[string]any {
	out := map[string]any{"sessionId": f.session}
	switch f.adapter {
	case "select-settings", "unconfirmed-settings":
		out["configOptions"] = []any{
			map[string]any{"id": "flag", "type": "boolean", "currentValue": true},
			map[string]any{"id": "profile", "category": "mode", "type": "select", "currentValue": f.mode, "options": []any{map[string]string{"value": "read-only"}}},
			map[string]any{"id": "size", "category": "model", "type": "select", "currentValue": f.model, "options": []any{map[string]any{"group": "Models", "options": []any{map[string]string{"value": "large"}}}}},
			map[string]any{"id": "depth", "category": "thought_level", "type": "select", "currentValue": f.effort, "options": []any{map[string]string{"value": "high"}}},
		}
	case "legacy-settings":
		out["modes"] = map[string]any{"currentModeId": f.mode, "availableModes": []any{map[string]string{"id": "read-only"}}}
		out["models"] = map[string]any{"currentModelId": f.model, "availableModels": []any{map[string]string{"modelId": "large"}}}
	}
	return out
}

func (f *settingsFixture) apply(method string, raw map[string]json.RawMessage) bool {
	values := map[string]string{}
	for k, v := range raw {
		var value string
		if json.Unmarshal(v, &value) != nil {
			return false
		}
		values[k] = value
	}
	if values["sessionId"] != f.session {
		return false
	}
	if f.adapter == "legacy-settings" {
		switch {
		case method == "session/set_mode" && values["modeId"] == "read-only":
			f.mode = "read-only"
		case method == "session/set_model" && values["modelId"] == "large":
			f.model = "large"
		default:
			return false
		}
		return true
	}
	if method != "session/set_config_option" {
		return false
	}
	switch {
	case values["configId"] == "profile" && values["value"] == "read-only":
		f.mode = "read-only"
	case values["configId"] == "size" && values["value"] == "large":
		if f.adapter != "unconfirmed-settings" {
			f.model = "large"
		}
	case values["configId"] == "depth" && values["value"] == "high":
		f.effort = "high"
	default:
		return false
	}
	return true
}

func TestConfigureRequiresAdvertisedAndConfirmedSessionSettings(t *testing.T) {
	for _, adapter := range []string{"select-settings", "legacy-settings", "unconfirmed-settings"} {
		t.Run(adapter, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			rt := initialized(t, ctx, adapter, acp.Config{Workspace: t.TempDir(), JobID: "work", AgentID: "fixture"})
			if _, err := rt.Configure(ctx, "", "large", ""); !errors.Is(err, acp.ErrNoSession) {
				t.Fatalf("before session: %v", err)
			}
			if _, err := rt.NewSession(ctx); err != nil {
				t.Fatal(err)
			}
			if effective, err := rt.Configure(ctx, "", "default", "default"); err != nil || effective != "small" {
				t.Fatalf("advertised model %q, %v", effective, err)
			}
			if _, err := rt.Configure(ctx, "", "unavailable", ""); err == nil || !strings.Contains(err.Error(), "does not offer") {
				t.Fatalf("unavailable model: %v", err)
			}
			effort := "high"
			if adapter == "legacy-settings" {
				effort = ""
			}
			effective, err := rt.Configure(ctx, "read-only", "large", effort)
			if adapter == "unconfirmed-settings" {
				if err == nil || !strings.Contains(err.Error(), "did not confirm") {
					t.Fatalf("missing confirmation: %q, %v", effective, err)
				}
				return
			}
			if err != nil || effective != "large" {
				t.Fatalf("selected model %q, %v", effective, err)
			}
			if effective, err = rt.Configure(ctx, "read-only", "large", effort); err != nil || effective != "large" {
				t.Fatalf("reselect model %q, %v", effective, err)
			}
		})
	}
}
