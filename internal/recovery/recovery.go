package recovery

import (
	"encoding/json"
	"errors"
	"github.com/gomnium/gomlin/internal/config"
	"strings"
)

func Destination(p config.Policy, text string) (int, error) {
	var choice struct {
		Role   string `json:"role"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &choice) != nil || choice.Reason == "" {
		return 0, errors.New("lead must return a role and reason")
	}
	i := p.Index(choice.Role)
	if i < 0 || choice.Role == "ci" {
		return 0, errors.New("lead chose an unconfigured workflow agent")
	}
	return i, nil
}
