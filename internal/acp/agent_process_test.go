package acp_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test executable doubles as an external ACP adapter.
func TestAgentProcess(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		return
	}
	mode := os.Args[3]
	if mode == "descendant" {
		for {
			time.Sleep(time.Hour)
		}
	}
	if mode == "short-lived-tool" {
		os.Exit(0)
	}
	if mode == "tool-launcher" {
		child := exec.Command(os.Args[0], "-test.run=^TestAgentProcess$", "--", "short-lived-tool")
		if err := child.Start(); err != nil {
			os.Exit(9)
		}
		fmt.Fprint(os.Stdout, child.Process.Pid)
		os.Exit(0)
	}
	fmt.Fprintln(os.Stderr, "fake agent diagnostic")
	if mode == "tree-crash" || mode == "tree" || mode == "tree-busy" || mode == "tree-separate-group" {
		child := exec.Command(os.Args[0], "-test.run=^TestAgentProcess$", "--", "descendant")
		child.Stdout = os.Stdout
		if mode == "tree-separate-group" || mode == "tree-busy" {
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		}
		if err := child.Start(); err != nil {
			os.Exit(9)
		}
		if err := os.WriteFile("processes", []byte(fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)), 0600); err != nil {
			os.Exit(9)
		}
	}
	if mode == "moved-group" {
		group, err := syscall.Getpgid(os.Getppid())
		if err != nil || syscall.Setpgid(0, group) != nil {
			os.Exit(9)
		}
	}
	if (mode == "process" || mode == "moved-group") && os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0600) != nil {
		os.Exit(9)
	}
	scan := bufio.NewScanner(os.Stdin)
	write := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = write.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(session string, update any) {
		_ = write.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update",
			"params": map[string]any{"sessionId": session, "update": update}})
	}
	workspace, _ := os.Getwd()
	session := "session:" + workspace
	settings := newSettingsFixture(session, mode)
	var waiting json.RawMessage
	var permissionPrompt json.RawMessage
	type permissionSelection struct {
		Kind string `json:"outcome"`
		ID   string `json:"optionId"`
	}
	var permissionOutcome permissionSelection
	requestPermission := func(options ...map[string]string) {
		_ = write.Encode(map[string]any{"jsonrpc": "2.0", "id": "permission-1", "method": "session/request_permission",
			"params": map[string]any{"sessionId": session, "toolCall": map[string]string{"toolCallId": "t1"}, "options": options}})
	}
	for scan.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params map[string]json.RawMessage
			Result json.RawMessage
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(2)
		}
		switch req.Method {
		case "":
			var result struct {
				Outcome permissionSelection `json:"outcome"`
			}
			if permissionPrompt == nil || string(req.ID) != `"permission-1"` ||
				json.Unmarshal(req.Result, &result) != nil || result.Outcome != permissionOutcome {
				os.Exit(8)
			}
			if mode == "permission-during-cancel" {
				reply(permissionPrompt, map[string]string{"stopReason": "cancelled"})
			} else {
				update(session, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "continuing the turn"}})
				reply(permissionPrompt, map[string]string{"stopReason": "end_turn"})
			}
			permissionPrompt = nil
		case "session/new":
			if mode == "tree-crash" {
				os.Exit(18)
			}
			var cwd string
			_ = json.Unmarshal(req.Params["cwd"], &cwd)
			if cwd != workspace || string(req.Params["mcpServers"]) != "[]" {
				os.Exit(4)
			}
			if mode == "early-update" {
				update(session, map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []string{}})
			}
			reply(req.ID, settings.advertised())
			if mode == "blocked-write" || mode == "crash-during-write" {
				var first [1]byte
				if _, err := os.Stdin.Read(first[:]); err != nil || first[0] != '{' {
					os.Exit(10)
				}
				if mode == "crash-during-write" {
					os.Exit(19)
				}
				update(session, map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "fixture"})
				time.Sleep(time.Hour)
			}
			if mode == "broken-pipe" {
				_ = os.Stdin.Close()
				update(session, map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "fixture"})
				time.Sleep(time.Hour)
			}
		case "session/set_config_option", "session/set_mode", "session/set_model":
			if !settings.apply(req.Method, req.Params) {
				os.Exit(11)
			}
			reply(req.ID, settings.advertised())
		case "session/load", "session/resume":
			var cwd, sid string
			_ = json.Unmarshal(req.Params["cwd"], &cwd)
			_ = json.Unmarshal(req.Params["sessionId"], &sid)
			if cwd != workspace || sid != session || string(req.Params["mcpServers"]) != "[]" ||
				(os.Args[3] == "resume-only") != (req.Method == "session/resume") || os.Args[3] == "no-load" {
				os.Exit(6)
			}
			if req.Method == "session/load" {
				update(session, map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]string{"type": "text", "text": "restored"}})
			}
			reply(req.ID, struct{}{})
		case "session/cancel":
			var sid string
			_ = json.Unmarshal(req.Params["sessionId"], &sid)
			if sid != session || len(req.ID) != 0 || waiting == nil {
				os.Exit(7)
			}
			if mode == "permission-during-cancel" {
				permissionPrompt = waiting
				waiting = nil
				permissionOutcome = permissionSelection{Kind: "cancelled"}
				requestPermission(map[string]string{"optionId": "deny-this-call", "name": "Deny", "kind": "reject_once"})
			} else if mode != "ignore-cancel" {
				reply(waiting, map[string]string{"stopReason": "cancelled"})
				waiting = nil
			}
		case "session/prompt":
			var sid string
			_ = json.Unmarshal(req.Params["sessionId"], &sid)
			var blocks []struct{ Type, Text string }
			if json.Unmarshal(req.Params["prompt"], &blocks) != nil || sid != session ||
				len(blocks) != 1 || blocks[0].Type != "text" {
				os.Exit(5)
			}
			if blocks[0].Text == "permission" {
				permissionPrompt = req.ID
				permissionOutcome = permissionSelection{Kind: "cancelled"}
				options := []map[string]string{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}}
				if mode == "permission-denial" {
					permissionOutcome = permissionSelection{Kind: "selected", ID: "deny-this-call"}
					options = append(options, map[string]string{"optionId": "cancel", "name": "Cancel turn", "kind": "reject_once"}, map[string]string{"optionId": "deny-this-call", "name": "Deny", "kind": "reject_once"})
				}
				requestPermission(options...)
				continue
			}
			if blocks[0].Text == "wait" {
				waiting = req.ID
				update(session, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "pending", "title": "Wait"})
				if mode == "tree-busy" {
					time.Sleep(time.Hour)
				}
				continue
			}
			if blocks[0].Text == "launch-tool" {
				launcher := exec.Command(os.Args[0], "-test.run=^TestAgentProcess$", "--", "tool-launcher")
				pid, err := launcher.Output()
				if err != nil || os.WriteFile("tool-pid", pid, 0600) != nil {
					os.Exit(9)
				}
				reply(req.ID, map[string]string{"stopReason": "end_turn"})
				continue
			}
			if mode == "stream-update" {
				update(session, json.RawMessage(blocks[0].Text))
				reply(req.ID, map[string]string{"stopReason": "end_turn"})
				continue
			}
			if blocks[0].Text != "hello" || waiting != nil {
				os.Exit(5)
			}
			switch mode {
			case "tool-update-missing-id":
				update(session, map[string]any{"sessionUpdate": "tool_call_update", "status": "completed"})
				reply(req.ID, map[string]string{"stopReason": "end_turn"})
				continue
			case "tool-call-null-title":
				update(session, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": nil})
				reply(req.ID, map[string]string{"stopReason": "end_turn"})
				continue
			case "tool-extension":
				update(session, map[string]any{"sessionUpdate": "_fixture_tool", "toolCallId": 42})
				reply(req.ID, map[string]string{"stopReason": "end_turn"})
				continue
			case "invalid-stop":
				reply(req.ID, map[string]string{"stopReason": "typo"})
				continue
			case "oversize":
				update(session, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": strings.Repeat("x", 2<<20)}})
			case "flood":
				for range 100 {
					update(session, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hi"}})
				}
			case "wrong-session", "unannounced-child":
				update("foreign", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hi"}})
			}
			update(session, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hi"}})
			update(session, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read"})
			update(session, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"})
			reply(req.ID, map[string]string{"stopReason": "end_turn"})
		case "initialize":
			wantCaps := "{}"
			if mode == "unannounced-child" {
				wantCaps = `{"_meta":{"terminal_output_delta":true},"subagents":{}}`
			}
			if string(req.Params["protocolVersion"]) != "1" || string(req.Params["clientCapabilities"]) != wantCaps {
				os.Exit(3)
			}
			version := 1
			switch mode {
			case "closed-stdout":
				_ = os.Stdout.Close()
				time.Sleep(time.Hour)
			case "crash":
				os.Exit(19)
			case "malformed":
				fmt.Fprintln(os.Stdout, "{invalid")
				continue
			case "omitted-negotiation":
				reply(req.ID, map[string]any{"protocolVersion": 1})
				continue
			case "null-agent-info":
				reply(req.ID, map[string]any{"protocolVersion": 1, "agentInfo": nil})
				continue
			case "missing-agent-name", "missing-agent-version", "null-agent-name", "null-agent-version", "nonstring-agent-version":
				info := map[string]any{"name": "fake-acp", "version": "1"}
				switch mode {
				case "missing-agent-name":
					delete(info, "name")
				case "missing-agent-version":
					delete(info, "version")
				case "null-agent-name":
					info["name"] = nil
				case "null-agent-version":
					info["version"] = nil
				case "nonstring-agent-version":
					info["version"] = 1
				}
				reply(req.ID, map[string]any{"protocolVersion": 1, "agentInfo": info})
				continue
			case "null-capabilities":
				reply(req.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": nil})
				continue
			case "null-loadSession", "null-promptCapabilities", "null-sessionCapabilities", "null-mcpCapabilities", "null-auth-capability":
				field := strings.TrimPrefix(mode, "null-")
				if field == "auth-capability" {
					field = "auth"
				}
				reply(req.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{field: nil}})
				continue
			case "null-image-capability":
				reply(req.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
					"promptCapabilities": map[string]any{"image": nil},
				}})
				continue
			case "boolean-auth":
				reply(req.ID, map[string]any{"protocolVersion": 1, "authMethods": false})
				continue
			case "null-auth":
				reply(req.ID, map[string]any{"protocolVersion": 1, "authMethods": nil})
				continue
			case "invalid-auth-entry":
				reply(req.ID, map[string]any{"protocolVersion": 1, "authMethods": []any{false}})
				continue
			case "mismatch":
				version = 2
			case "rpc-error":
				_ = write.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{
					"code": -32000, "message": "private fixture data", "data": map[string]string{"private": "payload"},
				}})
				continue
			}
			_ = write.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"protocolVersion": version, "agentCapabilities": map[string]any{
					"loadSession":         os.Args[3] != "no-load" && os.Args[3] != "resume-only",
					"sessionCapabilities": map[string]any{"resume": capabilitiesForResume(os.Args[3])},
					"promptCapabilities":  map[string]bool{"image": true},
				}, "agentInfo": map[string]string{"name": "fake-acp", "version": "1"},
			}})
		}
	}
	if mode == "moved-group" {
		time.Sleep(time.Hour)
	}
	if mode == "process" {
		_ = os.WriteFile("closed", []byte("stdin reached EOF"), 0600)
	}
	os.Exit(0)
}

func capabilitiesForResume(mode string) any {
	if mode == "resume-only" {
		return struct{}{}
	}
	return nil
}
