package planner

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestReadPlannerReply(t *testing.T) {
	draft := Plan{Ticket: Ticket{Title: "Hide the Tetris shortcut from dashboard Help", Body: "## Acceptance criteria\n\n1. Keep `T` working.\n2. Show the literal {brace}."}}
	data, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	for name, reply := range map[string]string{
		"plain": raw, "glued to commentary": "Checking the shortcut." + raw,
		"glued fence":    "Checking the shortcut.```gomlin-ticket\n" + raw + "\n```",
		"indented fence": "Checking the shortcut.\n  ~~~JSON  \n" + raw + "\n  ~~~",
		"fenced":         "Checking the shortcut.\n```json\n" + raw + "\n```",
		"explicit":       "Checking the shortcut.\r\n```gomlin-ticket\r\n" + raw + "\r\n```",
	} {
		t.Run(name, func(t *testing.T) {
			message, plan, err := ReadReply(reply)
			if err != nil || !reflect.DeepEqual(plan, &draft) || strings.Contains(message, "title") {
				t.Fatalf("message %q, draft %+v, error %v", message, plan, err)
			}
			if name != "plain" && message != "Checking the shortcut." {
				t.Fatalf("lost commentary: %q", message)
			}
		})
	}
	for _, reply := range []string{
		"1. Which key?\n2. Which views?", "The ticket preview is ready to approve in Gomlin.",
		`The config is {"shortcut":"T"}`, "Example:\n```go\n" + raw + "\n```",
	} {
		message, plan, err := ReadReply(reply)
		if err != nil || plan != nil || message != reply {
			t.Fatalf("discussion unexpectedly changed: %q, plan %+v, error %v", message, plan, err)
		}
	}
	for _, reply := range []string{raw + "\nWhich shortcut do you mean?", "```json\n" + raw + "\n```\nWhich shortcut do you mean?"} {
		message, plan, err := ReadReply(reply)
		if err != nil || plan != nil || message != "Which shortcut do you mean?" {
			t.Fatalf("question buried in JSON: %q, %+v, %v", message, plan, err)
		}
	}
	for _, reply := range []string{
		"Working." + raw + raw,
		raw + "\n```json\n" + raw + "\n```",
		"```json\n" + raw + "\n```\n" + raw,
		"Working." + strings.Replace(raw, `"body":`, `"unknown":true,"body":`, 1),
		"Working." + strings.TrimSuffix(raw, "}"),
		"Working." + strings.TrimSuffix(raw, "}") + `,"tasks":[{"key":"child","title":"child","body":"work","depends_on":[{"issue":"missing","required_state":"merged"}]}]}`,
		"Working." + strings.TrimSuffix(raw, "}") + `,"child":` + raw,
		"```gomlin-ticket\n[ " + raw + " ]\n```",
	} {
		_, plan, err := ReadReply(reply)
		if err == nil || plan != nil {
			t.Fatalf("accepted a broken proposal: %q: %+v, %v", reply, plan, err)
		}
	}
}
