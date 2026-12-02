package activity

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPermissionOnlyCarriesOperatorFields(t *testing.T) {
	f := Feed{agents: []Agent{
		{ID: "root", Tools: []Tool{{ID: "x", Title: "Wrong command"}}},
		{ID: "child", Tools: []Tool{{ID: "x", Title: "Test checkout"}}},
	}}
	for _, tc := range []struct{ raw, meta, want string }{
		{`{"toolCallId":"x"}`, "", "Tool description: Test checkout"},
		{`{"kind":"execute"}`, "", "Command text unavailable from the adapter."},
		{`{"kind":"execute","rawInput":{"command":["git","status"]}}`, `{"permission_prompt":{"description":"Check checkout"}}`, "Requested command: git status\nAgent's reason: Check checkout"},
		{`{"rawInput":{"cmd":"curl -H 'Authorization: Bearer secret-value'","env":{"SECRET":"do-not-show"}}}`, "", "Requested command: [sensitive details hidden]"},
	} {
		got := f.PermissionText("child", json.RawMessage(tc.raw), json.RawMessage(tc.meta))
		if got != tc.want || strings.Contains(got, "do-not-show") {
			t.Fatalf("got %q; want %q", got, tc.want)
		}
	}
}
