package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
)

// A real subprocess speaks the small subset of ACP used by this workflow.
func TestWorkflowAdapter(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "fixture-adapter" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	var invalidReviewReply string
	var rejectCorrection bool
	var changeValidCheck bool
	for scan.Scan() {
		var call struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal(scan.Bytes(), &call) != nil {
			os.Exit(2)
		}
		var value any = map[string]any{}
		switch call.Method {
		case "initialize":
			value = map[string]any{"protocolVersion": 1}
		case "session/new":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s", "update": map[string]string{"sessionUpdate": "session_info_update", "title": "Plan the next change"}}})
			value = map[string]any{"sessionId": "s", "modes": map[string]any{"currentModeId": "read-only", "availableModes": []map[string]string{{"id": "read-only", "name": "Read only"}}}}
		case "session/prompt":
			if strings.Contains(string(call.Params), "closing-turn-fixture") {
				if err := os.WriteFile("turn-started", nil, 0600); err != nil {
					os.Exit(5)
				}
				for {
					if _, err := os.Stat("finish-turn"); err == nil {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			if strings.Contains(string(call.Params), "cancelled-turn-fixture") {
				permission := map[string]any{"sessionId": "s", "toolCall": map[string]any{"kind": "execute", "toolCallId": "t1", "rawInput": map[string]string{"command": "git commit -m fixture", "justification": "Write the staged changes"}}, "options": []map[string]string{
					{"kind": "allow_once", "optionId": "allow"},
					{"kind": "reject_once", "optionId": "cancel"},
				}}
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": "p", "method": "session/request_permission", "params": permission})
				var answer struct {
					Result struct {
						Outcome struct{ OptionID string }
					}
				}
				if !scan.Scan() || json.Unmarshal(scan.Bytes(), &answer) != nil || answer.Result.Outcome.OptionID != "cancel" {
					os.Exit(4)
				}
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": map[string]any{"stopReason": "cancelled", "usage": map[string]int{"inputTokens": 30, "outputTokens": 5, "totalTokens": 35}}})
				continue
			}
			response := `{"status":"needs_input","message":"Which file?"}`
			if strings.Contains(string(call.Params), "worker-skill-fixture") && !strings.Contains(string(call.Params), "unused-fallback") {
				response = "worker fixture result"
			}
			if strings.Contains(string(call.Params), "answer-fixture") || strings.Contains(string(call.Params), "Role: review") {
				response = `{"status":"done","message":"verified"}`
				if !strings.Contains(string(call.Params), "Role: review") {
					if err := os.WriteFile("result.txt", []byte(string(call.Params)), 0600); err != nil {
						os.Exit(3)
					}
				}
			}
			if strings.Contains(string(call.Params), "review-changes-fixture") {
				response = `{"status":"changes","message":"The candidate needs repair"}`
			}
			if strings.Contains(string(call.Params), "structured-review-changes") && strings.Contains(string(call.Params), "Role: review") {
				response = `{"status":"changes","message":"The candidate needs repair","findings":[{"id":"A","kind":"blocker","criterion":1,"description":"Check fails"}]}`
			}
			if strings.Contains(string(call.Params), "Operator request:") {
				response = `{"title":"A ticket","body":"## Acceptance criteria\n\n1. The result file contains the request."}`
			}
			// The initial reopened-draft prompt deliberately gets a premature
			// proposal. Only the corrective turn receives a question.
			if strings.Contains(string(call.Params), draftQuestionPrompt) && !strings.Contains(string(call.Params), "Operator request:") {
				response = "Should B wait for A to merge?"
			}
			if strings.Contains(string(call.Params), "split-fixture") {
				response = `{"title":"Split work","body":"Tracking outcomes","tasks":[{"key":"a","title":"Task A","body":"answer-fixture A\n\n## Acceptance criteria\n\n1. The first result file is populated."},{"key":"b","title":"Task B","body":"answer-fixture B\n\n## Acceptance criteria\n\n1. The second result file is populated.","depends_on":[{"issue":"a","required_state":"merged"}]}]}`
			}
			if strings.Contains(string(call.Params), "INTERVIEW-INSTRUCTIONS") {
				response = "How are invoices tagged?"
			}
			if strings.Contains(string(call.Params), "DRAFT-INSTRUCTIONS") {
				response = "draft missing context or got interview skills"
				if !strings.Contains(string(call.Params), "INTERVIEW-INSTRUCTIONS") && strings.Contains(string(call.Params), "How are invoices tagged?") && strings.Contains(string(call.Params), "Use existing tags") {
					response = `{"title":"Classify invoices","body":"## Acceptance criteria\n\n1. The invoice receives the approved existing tag."}`
				}
			}
			if strings.Contains(string(call.Params), "Choose a repair role.") && strings.Contains(string(call.Params), "ROUTING-ONLY") && !strings.Contains(string(call.Params), "INTERVIEW-INSTRUCTIONS") {
				response = `{"role":"dev","reason":"Repair the failed verification"}`
			}
			if strings.Contains(string(call.Params), "finding-flow-fixture") {
				response = findingFlowReply(string(call.Params))
			}
			const bad = `{"status":"changes","message":"Bad citation","findings":[{"id":"A","kind":"blocker","criterion":999,"description":"Check fails","regression":"Check passed before the delta and now exits 1"}]}`
			prompt := string(call.Params)
			if strings.Contains(prompt, "second-review-fixture") && strings.Contains(prompt, "Role: review2") {
				response = `{"status":"changes","message":"Second reviewer found a blocker","findings":[{"id":"second","kind":"blocker","criterion":1,"description":"The second check fails"}]}`
			}
			if strings.Contains(prompt, "legacy-review-fixture") && strings.Contains(prompt, "Role: review") {
				invalidReviewReply = bad
				if strings.Contains(prompt, "correction-follow-up") {
					invalidReviewReply = strings.ReplaceAll(bad, `"kind":"blocker"`, `"kind":"follow_up"`)
				}
				response = invalidReviewReply
				if _, err := os.Stat(".git/retry-review-fixture"); err == nil {
					response = `{"status":"done","message":"Retried review"}`
				}
			}
			const badCheck = `{"status":"done","message":"Unchecked","checks":[{"id":"complete-criterion-text","status":"resolved"}]}`
			const duplicate = `{"status":"changes","message":"Duplicate","findings":[{"id":"complete-criterion-text","kind":"blocker","criterion":1,"description":"Checksum missing"}]}`
			const checked = `{"status":"done","message":"Checked","checks":[{"id":"complete-criterion-text","status":"resolved","evidence":"The report includes its checksum."}]}`
			if strings.Contains(prompt, "duplicate-review-fixture") && strings.Contains(prompt, "Role: review") {
				invalidReviewReply = duplicate
				response = duplicate
				rejectCorrection = strings.Contains(prompt, "duplicate-review-fixture invalid-duplicate")
				if strings.Contains(prompt, "invalid-check-") {
					invalidReviewReply, response = badCheck, badCheck
					rejectCorrection = strings.Contains(prompt, "invalid-check-rejected")
				}
				if _, err := os.Stat(".git/retry-review-fixture"); err == nil {
					response = checked
				}
			}

			const mixedChecks = `{"status":"changes","checks":[{"id":"A","status":"open","evidence":"A still fails"},{"id":"B","status":"resolved"}]}`
			if strings.Contains(prompt, "mixed-review-fixture") && strings.Contains(prompt, "Role: review") {
				invalidReviewReply, response = mixedChecks, mixedChecks
				changeValidCheck = strings.Contains(prompt, "mixed-review-fixture change-check")
			}
			if strings.Contains(prompt, "Correct the existing review decision") {
				if invalidReviewReply == mixedChecks {
					if !strings.Contains(prompt, "missing evidence") {
						os.Exit(8)
					}
					response = `{"status":"changes","checks":[{"id":"A","status":"open","evidence":"A still fails"},{"id":"B","status":"resolved","evidence":"B passes"}]}`
					if changeValidCheck {
						response = `{"status":"done","checks":[{"id":"A","status":"resolved","evidence":"A passes"},{"id":"B","status":"resolved","evidence":"B passes"}]}`
					}
				} else if invalidReviewReply == badCheck {
					if !strings.Contains(prompt, "missing evidence") || !strings.Contains(prompt, "Saved open findings") ||
						!strings.Contains(prompt, "Checksum missing") {
						os.Exit(8)
					}
					response = checked
					if rejectCorrection {
						response = badCheck
					}
				} else if invalidReviewReply == duplicate {
					if !strings.Contains(prompt, "complete-criterion-text") || !strings.Contains(prompt, "saved status: open") ||
						!strings.Contains(prompt, `1. Save the report\nincluding its checksum.\n\n ~~~text\n Checksum example\n ~~~`) {
						os.Exit(8)
					}
					response = checked
					if rejectCorrection {
						response = duplicate
					}
				} else if invalidReviewReply == "" || !strings.Contains(prompt, "cites unknown criterion 999") || !strings.Contains(prompt, "Allowed criterion IDs") {
					os.Exit(8)
				} else {
					response = strings.ReplaceAll(invalidReviewReply, `,"criterion":999`, "")
					if _, err := os.Stat(".git/invalid-review-correction"); err == nil {
						response = `{"status":"done","message":"Dropped the finding"}`
					}
				}
				invalidReviewReply = ""
				rejectCorrection = false
			}
			send := func(messageID, text string) {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": messageID, "content": map[string]string{"type": "text", "text": text}}}})
			}
			if strings.Contains(string(call.Params), "title-fixture") && !strings.Contains(string(call.Params), draftQuestionPrompt) {
				send("intro", "I checked the ")
				send("intro", "logo.")
				send("questions", "1. **Which mascot?**")
			} else if response == "worker fixture result" || strings.Contains(string(call.Params), "Report your decision as a final JSON object") || strings.Contains(string(call.Params), "Choose a repair role.") {
				send("intro", "I will inspect the current checkout.")
				send("progress", "I checked the tests.")
				send("progress", " The verification completed.")
				if strings.Contains(string(call.Params), "invalid-final-fixture") {
					send("earlier-decision", `{"status":"done","message":"an earlier draft"}`)
					response = "The final decision is unavailable."
				}
				middle := len(response) / 2
				send("final", response[:middle])
				send("final", response[middle:])
			} else {
				send("", response)
			}
			value = map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 12, "outputTokens": 6}}
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": value})
	}
	os.Exit(0)
}

type forgeFixture struct {
	issues.Provider
	project issues.Project
	issue   issues.Ticket
	note    issues.Note
	mr      issues.MR
	body    string
}

func (f *forgeFixture) Check(context.Context) error { return nil }
func (f *forgeFixture) Projects(context.Context, config.Config) ([]issues.Project, error) {
	return []issues.Project{f.project}, nil
}
func (f *forgeFixture) Tickets(_ context.Context, _ int64, label string) ([]issues.Ticket, error) {
	if slices.Contains(f.issue.Labels, label) {
		return []issues.Ticket{f.issue}, nil
	}
	return nil, nil
}
func (f *forgeFixture) Ticket(context.Context, int64, int64) (issues.Ticket, error) {
	return f.issue, nil
}
func (f *forgeFixture) Labels(_ context.Context, _, _ int64, add string, remove []string) error {
	f.issue.Labels = slices.DeleteFunc(f.issue.Labels, func(l string) bool { return slices.Contains(remove, l) })
	if add != "" && !slices.Contains(f.issue.Labels, add) {
		f.issue.Labels = append(f.issue.Labels, add)
	}
	return nil
}
func (f *forgeFixture) Comment(_ context.Context, _, _ int64, body string) (int64, error) {
	f.note.ID++
	f.note.Body = body
	return f.note.ID, nil
}
func (f *forgeFixture) NotesFor(context.Context, int64, int64) ([]issues.Note, error) {
	return []issues.Note{f.note}, nil
}
func (f *forgeFixture) FindOpenMR(context.Context, int64, string, string) (issues.MR, error) {
	return issues.MR{}, nil
}
func (f *forgeFixture) EnsureMR(ctx context.Context, _ int64, source, target, title, body string) (issues.MR, error) {
	sha, err := command(ctx, f.project.Clone, "git", "rev-parse", source)
	f.mr = issues.MR{ID: 17, Source: source, Target: target, Head: sha, State: "opened", Draft: true, URL: "https://example.test/mr/17"}
	f.body = body
	return f.mr, err
}
func (f *forgeFixture) GetMR(ctx context.Context, _, _ int64) (issues.MR, error) {
	return f.remoteCandidate(ctx, f.mr)
}
func (f *forgeFixture) remoteCandidate(ctx context.Context, m issues.MR) (issues.MR, error) {
	if m.State == "opened" && f.project.Clone != "" {
		head, err := command(ctx, f.project.Clone, "git", "rev-parse", "refs/heads/"+m.Source)
		if err != nil {
			return m, err
		}
		m.Head = head
	}
	return m, nil
}
func (f *forgeFixture) SetMRDraft(_ context.Context, _ int64, m issues.MR, draft bool) error {
	if m.ID != f.mr.ID {
		return fmt.Errorf("unexpected MR %d", m.ID)
	}
	f.mr.Draft = draft
	return nil
}
func (f *forgeFixture) PipelineState(context.Context, int64, int64, string) (string, error) {
	return "success", nil
}

func TestQueuedIssueRestartQuestionReviewAndManualMerge(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	t.Setenv("GIT_AUTHOR_NAME", "Fixture")
	t.Setenv("GIT_COMMITTER_NAME", "Fixture")
	t.Setenv("GIT_AUTHOR_EMAIL", "bot@example.test")
	t.Setenv("GIT_COMMITTER_EMAIL", "bot@example.test")
	repo := t.TempDir()
	for _, args := range [][]string{{"git", "init", "-b", "main"}, {"git", "commit", "--allow-empty", "-m", "start"}} {
		if _, err := command(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit := 2
	cfg := config.Config{StateDir: t.TempDir(), MaxTickets: 1, MaxRunners: 1, PollSeconds: 10, Profiles: map[string]config.Profile{"test": {Provider: "local", Command: []string{exe, "-test.run=^TestWorkflowAdapter$", "--", "fixture-adapter"}}}}
	cfg.Policy = config.Policy{Workflow: []string{"dev", "review", "ci"}, Planner: "plan", Roles: map[string]config.Role{"dev": {Kind: "developer", Agent: "test"}, "plan": {Kind: "planner", Agent: "test"}, "review": {Kind: "reviewer", Agent: "test"}}, Target: "main", Verify: "test -s result.txt", MaxTickets: 1, MaxRunners: 1, RepairLimit: &limit}
	f := &forgeFixture{project: issues.Project{ID: 5, Name: "g/p", Clone: repo, Branch: "main", Policy: cfg.Policy}, issue: issues.Ticket{ID: 3, Title: "A manual issue", Body: "Implement request", State: "opened", Labels: []string{issues.Ready}}}
	open := func() (*Engine, *model.Store) {
		db, err := model.Open(ctx, cfg.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		e, err := New(ctx, cfg, f, db)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		return e, db
	}
	e, db := open()
	step := func() Overview {
		t.Helper()
		if err := e.cycle(ctx); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		v, err := e.Overview(ctx)
		if err != nil || v.Error != "" {
			t.Fatalf("overview: %s %v", v.Error, err)
		}
		return v
	}
	v := step()
	if len(v.Jobs) != 1 || v.Jobs[0].Status != Waiting || v.Active != 1 || v.Workers != 0 {
		t.Fatalf("first turn: %+v", v)
	}
	db.Close()
	f.project.Policy.Verify = "exit 93"
	e, db = open()
	defer db.Close()
	if v = step(); v.Jobs[0].Status != Waiting || f.note.ID != 1 {
		t.Fatalf("question after restart: %+v notes=%d", v, f.note.ID)
	}
	f.Comment(ctx, 5, 3, "answer-fixture")
	f.Labels(ctx, 5, 3, issues.Continue, nil)
	for range 6 {
		v = step()
		if v.Jobs[0].Status == Ready {
			break
		}
	}
	if v.Jobs[0].Status != Ready || v.Active != 0 || f.mr.Target != "main" || f.mr.Draft || f.body != "Closes #3" || len(v.Jobs[0].Sessions) != 3 {
		t.Fatalf("expected verified MR and released slot, got %+v, MR %+v", v, f.mr)
	}
	first, review := v.Jobs[0].Sessions[0], v.Jobs[0].Sessions[2]
	if first.Decision != "needs_input" || first.Message == "" || review.Decision != "done" || review.Outcome != "Approved" || review.Message == "" {
		t.Fatalf("workflow decisions did not reach history: %+v %+v", first, review)
	}
	if _, err := os.Stat(filepath.Join(e.workspace(&model.Run{ProjectID: 5, IssueID: 3}), "result.txt")); err != nil {
		t.Fatal(err)
	}
	f.mr.State = "merged"
	if v = step(); v.Jobs[0].Status != Merged {
		t.Fatalf("after manual merge: %+v", v)
	}
}
