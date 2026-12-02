package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

type choice struct {
	Value   string `json:"value"`
	Options []struct {
		Value string `json:"value"`
	} `json:"options"`
}
type selector struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Type     string   `json:"type"`
	Current  string   `json:"currentValue"`
	Options  []choice `json:"options"`
}

func (s *selector) UnmarshalJSON(data []byte) error {
	var kind struct{ Type string }
	if err := json.Unmarshal(data, &kind); err != nil {
		return err
	}
	if kind.Type != "select" {
		return nil
	}
	type plain selector
	return json.Unmarshal(data, (*plain)(s))
}

type sessionSettings struct {
	Options []selector `json:"configOptions"`
	Modes   *struct {
		Current   string `json:"currentModeId"`
		Available []struct {
			ID string `json:"id"`
		} `json:"availableModes"`
	} `json:"modes"`
	Models *struct {
		Current   string `json:"currentModelId"`
		Available []struct {
			ID string `json:"modelId"`
		} `json:"availableModels"`
	} `json:"models"`
}

// Configure applies advertised session settings and returns the effective model when known.
func (r *AgentRuntime) Configure(ctx context.Context, mode, model, effort string) (string, error) {
	if !r.operation.TryLock() {
		return "", ErrBusy
	}
	defer r.operation.Unlock()
	id := r.session()
	if id == "" {
		return "", ErrNoSession
	}
	requested := []struct{ category, value string }{{"mode", mode}, {"model", model}, {"thought_level", effort}}
	for _, s := range requested {
		if s.value == "" || (s.value == "default" && s.category != "mode") {
			continue
		}
		if err := r.selectValue(ctx, id, s.category, s.value); err != nil {
			return "", err
		}
	}
	for _, s := range requested {
		if s.value != "" && (s.value != "default" || s.category == "mode") && r.currentSetting(s.category) != s.value {
			return "", fmt.Errorf("ACP adapter changed the requested %s while applying session settings", s.category)
		}
	}
	return r.currentSetting("model"), nil
}
func (r *AgentRuntime) currentSetting(category string) string {
	for _, o := range r.settings.Options {
		if o.Category == category && o.Type == "select" {
			return o.Current
		}
	}
	if category == "model" && r.settings.Models != nil {
		return r.settings.Models.Current
	}
	if category == "mode" && r.settings.Modes != nil {
		return r.settings.Modes.Current
	}
	return ""
}
func (r *AgentRuntime) selectValue(ctx context.Context, id, category, value string) error {
	unsupported := fmt.Errorf("ACP session does not offer requested %s value %q", category, value)
	for _, o := range r.settings.Options {
		if o.Category != category {
			continue
		}
		if o.Type != "select" || o.ID == "" {
			continue
		}
		if o.Current == value {
			return nil
		}
		allowed := slices.ContainsFunc(o.Options, func(c choice) bool {
			if c.Value == value {
				return true
			}
			for _, v := range c.Options {
				if v.Value == value {
					return true
				}
			}
			return false
		})
		if !allowed {
			continue
		}
		var res sessionSettings
		if err := r.call(ctx, "session/set_config_option", map[string]string{"sessionId": id, "configId": o.ID, "value": value}, &res); err != nil {
			return err
		}
		r.settings.Options = res.Options
		for _, updated := range res.Options {
			if updated.ID == o.ID && updated.Current == value {
				return nil
			}
		}
		return errors.New("ACP adapter did not confirm requested session setting")
	}
	if r.settings.Options != nil {
		return unsupported
	}
	switch category {
	case "mode":
		m := r.settings.Modes
		if m != nil {
			for _, v := range m.Available {
				if v.ID == value {
					if m.Current == value {
						return nil
					}
					var reply struct{}
					if err := r.call(ctx, "session/set_mode", map[string]string{"sessionId": id, "modeId": value}, &reply); err != nil {
						return err
					}
					m.Current = value
					return nil
				}
			}
		}
	case "model":
		m := r.settings.Models
		if m != nil {
			for _, v := range m.Available {
				if v.ID == value {
					if m.Current == value {
						return nil
					}
					var reply struct{}
					if err := r.call(ctx, "session/set_model", map[string]string{"sessionId": id, "modelId": value}, &reply); err != nil {
						return err
					}
					m.Current = value
					return nil
				}
			}
		}
	}
	return unsupported
}
