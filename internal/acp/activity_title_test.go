package acp

import (
	"encoding/json"
	"testing"
)

func TestRootTitleOutsidePrompt(t *testing.T) {
	p := transport{sessionID: "root", children: map[string]string{"child": "root"}}
	for _, tc := range []struct{ id, json, want string }{
		{"root", `{"title":"New mascot"}`, "New mascot"},
		{"root", `{"updatedAt":"2026-11-23"}`, "New mascot"},
		{"child", `{"title":"Subtask"}`, "New mascot"},
		{"root", `{"title":null}`, ""},
	} {
		if err := p.routeEvent(Event{SessionID: tc.id, Kind: "session_info_update", Update: []byte(tc.json)}); err != nil || p.sessionTitle != tc.want {
			t.Fatalf("title %q, error %v; want %q", p.sessionTitle, err, tc.want)
		}
	}
}

func TestActivityShowsLocalFileAndOmitsRawToolData(t *testing.T) {
	p := transport{workspace: "/work"}
	for _, tc := range []struct{ update, want string }{
		{`{"kind":"read","toolCallId":"one","locations":[{"path":"/work/view.go"}],"rawInput":{"token":"private"}}`, "Read files · view.go"},
		{`{"toolCallId":"one","status":"completed"}`, "Read files · view.go · completed"},
		{`{"kind":"edit","toolCallId":"two","locations":[{"path":"/other/private"}]}`, "Edit files"},
	} {
		if got := p.toolActivity(json.RawMessage(tc.update)); got != tc.want {
			t.Fatalf("activity %q, want %q", got, tc.want)
		}
	}
}
