package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var errDecision = errors.New("Agent reply had no valid workflow decision")

// Only a complete decision or an explicitly fenced final decision can advance
// a job. Never search arbitrary prose, tool output, or an earlier agent message
// for a status that could create or publish a merge request.
func decodeDecision(reply string, out *result) error {
	payload := strings.TrimSpace(reply)
	if payload == "" {
		return fmt.Errorf("%w: final message was empty", errDecision)
	}
	const fence = "```"
	if strings.HasSuffix(payload, fence) {
		body := strings.TrimSpace(strings.TrimSuffix(payload, fence))
		start := strings.LastIndex(body, "\n"+fence)
		if start >= 0 {
			body = body[start+1:]
		}
		first, rest, ok := strings.Cut(body, "\n")
		if ok && (strings.TrimSpace(first) == fence || strings.EqualFold(strings.TrimSpace(first), fence+"json")) {
			payload = strings.TrimSpace(rest)
		}
	}
	if err := json.Unmarshal([]byte(payload), out); err != nil {
		return fmt.Errorf("%w: final message was not a JSON decision", errDecision)
	}
	switch out.Status {
	case "done", "changes":
		return nil
	case "needs_input":
		if strings.TrimSpace(out.Message) != "" {
			return nil
		}
		return fmt.Errorf("%w: needs_input requires a question", errDecision)
	default:
		return fmt.Errorf("%w: expected done, needs_input or changes", errDecision)
	}
}
