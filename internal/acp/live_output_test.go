package acp

import (
	"testing"
)

func TestChildOutputStaysOutOfPromptEvents(t *testing.T) {
	p := transport{sessionID: "root", children: map[string]string{}, events: make(chan Event, 8), pending: &request{method: "session/prompt"}}
	p.feed.Start("root")
	send := func(id, kind, raw string) {
		t.Helper()
		if err := p.routeEvent(Event{SessionID: id, Kind: kind, Update: []byte(raw)}); err != nil {
			t.Fatal(err)
		}
	}
	send("root", "subagent_update", `{"sessionId":"child","title":"Run tests"}`)
	send("child", "agent_message_chunk", `{"content":{"type":"text","text":"Only the child sees this"}}`)
	send("root", "agent_message_chunk", `{"content":{"type":"text","text":"Developer response"}}`)
	s := p.feed.Snapshot()
	if len(s.Agents) != 2 || s.Agents[0].Message != "Developer response" || s.Agents[1].Message != "Only the child sees this" || len(p.events) != 1 {
		t.Fatal(s)
	}
	if ev := <-p.events; ev.SessionID != "root" {
		t.Fatal(ev)
	}
}
