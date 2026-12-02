package activity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFeedRoutesPartialUpdatesAndRedactsOutput(t *testing.T) {
	var f Feed
	f.Start("root")
	now := time.Unix(123, 0)
	f.Child("sub", "root", []byte(`{"title":"Check tests","state":{"state":"running"}}`), now)
	emit := func(id, parent, kind, raw string) { f.Observe(id, parent, kind, []byte(raw), now) }
	emit("root", "", "agent_message_chunk", `{"content":{"type":"text","text":"Parent only"}}`)
	emit("sub", "root", "agent_message_chunk", `{"messageId":"a","content":{"type":"text","text":"Test "}}`)
	emit("sub", "root", "agent_message_chunk", `{"messageId":"a","content":{"type":"text","text":"suite"}}`)
	emit("sub", "root", "agent_thought_chunk", `{"content":{"type":"text","text":"private thought"}}`)
	emit("sub", "root", "tool_call", `{"toolCallId":"1","kind":"execute","title":"go test","status":"in_progress","rawInput":{"token":"private input"}}`)
	emit("sub", "root", "tool_call_update", `{"toolCallId":"1","_meta":{"terminal_output_delta":{"terminal_id":"1","data":"Authorization: Bear"}}}`)
	emit("sub", "root", "tool_call", `{"toolCallId":"2","title":"lint"}`)
	emit("sub", "root", "tool_call_update", `{"toolCallId":"1","status":"completed","_meta":{"terminal_output_delta":{"terminal_id":"1","data":"er secretvalue\nPASS"}}}`)
	emit("sub", "root", "state_update", `{"state":"idle","stopReason":"end_turn"}`)
	got := f.Snapshot()
	a := got.Agents[1]
	if a.Title != "Check tests" || a.Parent != "root" || a.State != "finished" || a.Message != "Test suite" || got.Agents[0].Message != "Parent only" {
		t.Fatal(got)
	}
	if len(a.Tools) != 2 || a.Tools[1].Title != "go test" || !strings.Contains(a.Tools[1].Output, "PASS") {
		t.Fatal(a.Tools)
	}
	data, _ := json.Marshal(got)
	for _, s := range []string{"secretvalue", "private input", "private thought"} {
		if strings.Contains(string(data), s) {
			t.Fatalf("leaked %s", s)
		}
	}
	emit("sub", "root", "agent_message_chunk", `{"messageId":"b","content":{"type":"text","text":"Next"}}`)
	emit("sub", "root", "tool_call_update", `{"toolCallId":"1","content":[{"type":"content","content":{"type":"text","text":"final"}}]}`)
	next := f.Snapshot().Agents[1]
	if next.Message != "Next" || next.Tools[1].Output != "final" || a.Tools[1].Output == next.Tools[1].Output {
		t.Fatal("mutable snapshot or wrong replacement")
	}
}

func TestFeedBounds(t *testing.T) {
	var f Feed
	f.Start("root")
	now := time.Now()
	for i := range maxAgents + 1 {
		f.Child(fmt.Sprint(i), "root", []byte("{}"), now)
	}
	for i := range maxEvents + 5 {
		f.Observe("root", "", "tool_call", []byte(fmt.Sprintf(`{"toolCallId":"%d","title":"test %d"}`, i, i)), now)
	}
	payload, _ := json.Marshal(map[string]any{"content": map[string]string{"type": "text", "text": strings.Repeat("日", maxText) + "END"}})
	f.Observe("root", "", "agent_message_chunk", payload, now)
	s := f.Snapshot()
	a := s.Agents[0]
	if !s.Limited || len(s.Agents) != maxAgents || len(a.Events) != maxEvents || len(a.Tools) != maxTools || !strings.HasSuffix(a.Message, "END") || len(a.Message) > maxText+3 {
		t.Fatal("feed bounds")
	}
}
