package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/acp"
	"github.com/gomnium/gomlin/internal/agent"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/planner"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/recovery"
	"github.com/gomnium/gomlin/internal/state"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	errSessionStart    = errors.New("could not start agent session")
	errProviderOutcome = errors.New("provider outcome pending")
	errMRSync          = errors.New("merge request transition pending")
)

type result struct {
	Status      string            `json:"status"`
	Message     string            `json:"message"`
	Findings    []reviewFinding   `json:"findings"`
	Checks      []findingResponse `json:"checks"`
	Responses   []findingResponse `json:"responses"`
	destination int
}

// Keep the supplied issue available to repository skills without putting it
// in the working tree, candidate commit, or a shell command.
func writeTicketContext(dir string, ticket issues.Ticket) error {
	metadata := filepath.Join(dir, ".git")
	info, err := os.Lstat(metadata)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("ticket checkout has no local Git metadata directory")
	}
	return state.WriteJSON(filepath.Join(metadata, "gomlin-ticket.json"), struct {
		Issue int64  `json:"issue"`
		Title string `json:"title"`
		Body  string `json:"description"`
	}{ticket.ID, ticket.Title, ticket.Body})
}

func (e *Engine) ask(ctx context.Context, r *model.Run, s Snapshot, name, task, msg string, decision *result, validate func(*agent.Session) error) (string, error) {
	role := s.Policy.Roles[name].ForTask(task)
	dir := e.workspace(r)
	if err := writeTicketContext(dir, s.Ticket); err != nil {
		return "", fmt.Errorf("%w: write local ticket context: %w", errSessionStart, err)
	}
	a, closeAgent, err := e.openTicketAgent(ctx, dir, int64(r.ProjectID), role, s.Profiles[role.Agent])
	if err != nil {
		return "", fmt.Errorf("%w: %w", errSessionStart, err)
	}
	defer closeAgent()
	started := time.Now().UTC()
	e.mu.Lock()
	e.live[r.ID] = liveTurn{session: a, role: name, started: started}
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.live, r.ID); e.mu.Unlock() }()
	if role.Kind == "developer" && e.Cfg.DeveloperAccess[role.Agent].ReadIssues {
		msg += "\nCurrent project issues are available at $GOMLIN_ISSUES_URL/<issue-number> (GET)."
	}
	reply, err := a.PromptFinal(ctx, agent.Instructions(role, s.Skills)+"\n"+msg)
	if err == nil {
		if task == config.Repair {
			decision.destination, err = recovery.Destination(s.Policy, reply)
			if err == nil {
				decision.Status, decision.Message = "repair_routed", reply
			}
		} else {
			err = decodeDecision(reply, decision)
		}
	}
	if err == nil && validate != nil {
		err = validate(a)
	}
	activity, usage := a.Status()
	var ledger []pricing.Entry
	if r.Usage != "" {
		if decode := json.Unmarshal([]byte(r.Usage), &ledger); decode != nil {
			return "", decode
		}
	}
	entry := pricing.Entry{Role: name, Agent: role.Agent, Model: role.Model, Usage: usage,
		SessionID: activity.SessionID, StartedAt: started.Unix()}
	profile := s.Profiles[role.Agent]
	e.prices.Estimate(&entry, profile.Provider, profile.Rates)
	entry.DurationMS = time.Since(started).Milliseconds()
	entry.Outcome = "Turn completed"
	if err != nil {
		entry.Outcome = err.Error()
	} else {
		entry.Decision, entry.Message = decision.Status, decision.Message
		switch decision.Status {
		case "changes":
			entry.Outcome = "Changes requested"
		case "needs_input":
			entry.Outcome = "Needs input"
		case "repair_routed":
			entry.Outcome = "Repair routed"
		case "done":
			entry.Outcome = "Completed"
			if role.Kind == "reviewer" {
				entry.Outcome = "Approved"
			}
		}
	}
	if task != config.Repair {
		entry.RepairTrigger = r.RepairTrigger
		r.RepairTrigger = ""
	}
	ledger = append(ledger, entry)
	u, _ := json.Marshal(ledger)
	r.Usage = string(u)
	return reply, err
}

// step holds turn at workflow transitions and releases it for I/O so
// polling can record outcomes while the worker is active.
func (e *Engine) step(ctx context.Context, r *model.Run) (err error) {
	previousUsage := r.Usage
	defer func() {
		if cancelled := ctx.Err(); cancelled != nil && r.Usage != previousUsage {
			// Preserve the finished turn and its trigger without advancing the
			// workflow. Reconciliation can resume on the next server start.
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			err = cancelled
			if saveErr := r.Update(saveCtx, e.Store.Client, "Usage", "RepairTrigger"); saveErr != nil {
				err = errors.Join(err, fmt.Errorf("save interrupted session: %w", saveErr))
			}
			return
		}
		if outcome, ok := e.pendingOutcomes[r.ID]; ok {
			err = e.applyOutcome(ctx, r, outcome)
		}
	}()
	if _, pending := e.pendingOutcomes[r.ID]; pending {
		return nil
	}
	var s Snapshot
	if err := json.Unmarshal([]byte(r.Policy), &s); err != nil {
		return err
	}
	retry := retryableReview(r, s)
	err = e.advance(ctx, r, s, retry)
	if _, pending := e.pendingOutcomes[r.ID]; pending {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	if review, x := readReview(r); x == nil && review.AwaitingDecision {
		return err
	}
	if authRequired(err) {
		r.Status = authStatus(r.Status)
		r.Detail = err.Error()
		if retry {
			r.Detail = retryReviewFailed + r.Detail
		}
		return r.Update(ctx, e.Store.Client)
	}
	if errors.Is(err, errMRSync) {
		r.Detail = err.Error()
		if retry {
			r.Detail = retryReviewFailed + r.Detail
		}
		return r.Update(ctx, e.Store.Client)
	}

	if retry && !errors.Is(err, errReviewBlockers) && !strings.HasPrefix(err.Error(), rejectedCorrection) {
		r.Status = Blocked
		r.Detail = retryReviewFailed + err.Error()
		return e.saveBlocked(ctx, r)
	}

	// Failures of a deterministic check or agent turn enter bounded recovery.
	r.Detail = err.Error()
	var stopped *agent.Interrupted
	if errors.As(err, &stopped) || errors.Is(err, errSessionStart) || errors.Is(err, errDecision) || r.Rounds >= *s.Policy.RepairLimit {
		r.Status = Blocked
		return e.saveBlocked(ctx, r)
	}
	dev, ok := s.Policy.Developer()
	if !ok {
		r.Status = Blocked
		return e.saveBlocked(ctx, r)
	}
	next := s.Policy.Index(dev)
	if s.Policy.Lead != "" && !errors.Is(err, errReviewBlockers) {
		msg := fmt.Sprintf("Issue: %s\nFailure: %s\nPrevious feedback: %s\nConfigured workflow: %v\nChoose a repair role. Return JSON with string fields role and reason.", s.Ticket.Title, r.Detail, r.Feedback, s.Policy.Workflow)
		var route result
		choice, x := stepIO(e, r, func() (string, error) {
			return e.ask(ctx, r, s, s.Policy.Lead, config.Repair, msg, &route, nil)
		})
		if _, pending := e.pendingOutcomes[r.ID]; pending {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if x != nil {
			r.Detail += "\nLead: " + x.Error()
			r.Status = Blocked
			return e.saveBlocked(ctx, r)
		}
		next = route.destination
		r.Detail += "\nLead: " + choice
	}
	// Publish the repair trigger with its destination. If the write fails,
	// the shutdown handler still sees the trigger state of the finished turn.
	routed := *r
	routed.Rounds++
	routed.RepairTrigger = r.Detail
	routed.Position = next
	routed.Status = Running
	routed.Feedback = r.Detail
	if err := routed.Update(ctx, e.Store.Client); err != nil {
		return err
	}
	*r = routed
	return nil
}
func authRequired(err error) bool {
	var auth *acp.SetupError
	var login interface{ AuthenticationRequired() bool }
	return (errors.As(err, &auth) && strings.Contains(auth.Class, "auth")) ||
		(errors.As(err, &login) && login.AuthenticationRequired())
}

func authStatus(status string) string {
	if status == publishing || status == publishingAuth {
		return publishingAuth
	}
	return Auth
}

func (e *Engine) saveBlocked(ctx context.Context, r *model.Run) error {
	if x := r.Update(ctx, e.Store.Client); x != nil {
		return x
	}
	return e.stepWrite(r, func() error {
		return e.Forge.Labels(ctx, int64(r.ProjectID), int64(r.IssueID), issues.Blocked, []string{issues.Running, issues.Ready})
	})
}
func (e *Engine) advance(ctx context.Context, r *model.Run, s Snapshot, retry bool) error {
	if len(e.Cfg.Accounts) > 0 {
		project, err := e.Project(int64(r.ProjectID))
		if err != nil {
			return err
		}
		if project.Clone != s.Repo {
			return errors.New("enrolled repository URL changed since ticket admission")
		}
		account := e.Cfg.Connections()[project.Account]
		ctx = gitContext(ctx, s.Repo, account.URL, account.TokenFile)
	} else {
		ctx = gitContext(ctx, s.Repo, e.Cfg.GitLab.URL, e.Cfg.GitLab.TokenFile)
	}
	pid, iid := int64(r.ProjectID), int64(r.IssueID)
	dir := e.workspace(r)
	branch := ticketBranch(*r)
	target := ticketTarget(*r, s)
	if retry {
		if err := e.stepWrite(r, func() error {
			return e.confirmReviewCandidate(ctx, r, s, branch)
		}); err != nil {
			return err
		}
	} else if r.Family > 0 {
		if target == s.Policy.Target || target == s.DefaultBranch {
			return errors.New("invalid integration target")
		}
		if err := e.stepWrite(r, func() error {
			return e.Forge.EnsureBranch(ctx, pid, target, s.Policy.Target)
		}); err != nil {
			return err
		}
	}
	checkoutBase := target
	if r.Children != "" {
		checkoutBase = branch
	}
	if !retry {
		if err := e.stepWrite(r, func() error {
			return checkout(ctx, dir, s.Repo, checkoutBase, branch)
		}); err != nil {
			return err
		}
	}
	if r.Status == publishing || r.Status == publishingAuth {
		return e.publishDeveloper(ctx, r, s, branch, target)
	}
	if r.Children != "" && r.MergeRequest == 0 {
		if _, err := e.stepGit(ctx, r, dir, "fetch", "origin", branch); err != nil {
			return err
		}
		if _, err := e.stepGit(ctx, r, dir, "merge", "--ff-only", "FETCH_HEAD"); err != nil {
			return err
		}
		r.Position = 0
		for r.Position < len(s.Policy.Workflow) {
			name := s.Policy.Workflow[r.Position]
			if name == "ci" || s.Policy.Roles[name].Kind == "reviewer" {
				break
			}
			r.Position++
		}
		if err := e.ensureMR(ctx, r, s, branch, target); err != nil {
			return err
		}
	}
	if r.Status == Auth {
		r.Status = Running
	}
	if r.MergeRequest > 0 {
		m, err := e.currentMR(ctx, r, branch, target)
		if err != nil || m.State == "merged" {
			return err
		}
		if m.Head != r.Head {
			recheck := r.Position >= recheckPosition(s)
			if err := e.followCandidate(ctx, r, s, m); err != nil || recheck {
				return err
			}
		} else if err := e.setDraft(ctx, r, m, true); err != nil {
			return err
		}
	}
	if r.Position < len(s.Policy.Workflow) {
		name := s.Policy.Workflow[r.Position]
		if name == "ci" {
			base, updated, err := e.syncTarget(ctx, r, s, branch, target)
			if err != nil || updated {
				return err
			}
			ok, err := e.checkDuringStep(ctx, r, s, base)
			if err != nil || !ok {
				return err
			}
		} else {
			role := s.Policy.Roles[name]
			prompt := fmt.Sprintf("Role: %s\nTicket #%d: %s\n%s\nFeedback from operator or previous stage:\n%s\nUse existing working-tree edits. Leave verified developer edits in the working tree and return done. A commit or push requested by this ticket or its skills is performed by Gomlin after that handoff. Git metadata is managed by the server. The admitted issue is available in .git/gomlin-ticket.json. Report your decision as a final JSON object with status (done, needs_input or changes) and message. Use needs_input only for a question that requires the operator. A reviewer must examine the change against the ticket before reporting done.", name, iid, s.Ticket.Title, s.Ticket.Body, r.Feedback)
			review, err := readReview(r)
			if err != nil {
				return err
			}
			sameStage := review.Stage != nil && *review.Stage == r.Position
			currentReview := sameStage && review.Commit == r.Head && r.Head != ""
			if role.Kind == "reviewer" && review.AwaitingDecision {
				if currentReview {
					return e.finishReview(ctx, r, review)
				}
				review.AwaitingDecision = false
				review.save(r)
			}
			if role.Kind == "reviewer" && !retry && currentReview && len(review.open()) == 0 && review.OperatorChange == "" {
				r.Position++
				r.Detail = ""
				return r.Update(ctx, e.Store.Client)
			}
			if role.Kind == "reviewer" {
				if err := e.checkReviewHead(ctx, r); err != nil {
					return err
				}
			}
			var reviewBase string
			if role.Kind == "reviewer" && (review.Commit == "" || (review.Stage != nil && !sameStage)) {
				base, err := e.targetCommit(ctx, r, target)
				if err != nil {
					return err
				}
				reviewBase, err = command(ctx, dir, "git", "merge-base", base, r.Head)
				if err != nil {
					return err
				}
			}
			criteria := planner.CriterionTexts(s.Ticket.Body)
			if role.Kind == "reviewer" || role.Kind == "developer" {
				prompt += review.prompt(role.Kind, r.Head, reviewBase, criteria)
			}
			var out result
			var validate func(*agent.Session) error
			if role.Kind == "reviewer" {
				validate = func(a *agent.Session) error {
					if err := e.completeReviewTurn(ctx, r, &review, criteria, &out, a.PromptFinal); err != nil {
						return err
					}
					if out.Status == "done" && len(review.open()) > 0 {
						out.Status = "changes"
					}
					return nil
				}
			} else if role.Kind == "developer" {
				validate = func(*agent.Session) error {
					if out.Status == "done" {
						return validateResponses(review.open(), out.Responses, "fixed", "unresolved")
					}
					return nil
				}
			}
			_, err = stepIO(e, r, func() (string, error) {
				return e.ask(ctx, r, s, name, "", prompt, &out, validate)
			})
			if err != nil {
				return err
			}
			if role.Kind == "reviewer" && out.Status != "needs_input" {
				return e.finishReview(ctx, r, review)
			}
			switch out.Status {
			case "needs_input":
				return e.waitForAnswer(ctx, r, out.Message)
			case "changes":
				return fmt.Errorf("changes requested: %s", out.Message)
			case "done":
			default:
				return fmt.Errorf("unknown agent decision %q", out.Status)
			}
			r.Feedback = out.Message
			if role.Kind == "developer" {
				review.Responses = out.Responses
				review.save(r)
				// Retry publication from the saved checkout and session
				// if GitLab is unavailable after the developer finishes.
				r.Status = publishing
				if err = r.Update(ctx, e.Store.Client); err != nil {
					return err
				}
				return e.publishDeveloper(ctx, r, s, branch, target)
			}
		}
		r.Position++
		r.Detail = ""
		return r.Update(ctx, e.Store.Client)
	}
	if r.Head == "" || r.MergeRequest == 0 {
		return errors.New("workflow finished without a candidate merge request")
	}

	if r.Family > 0 {
		// Siblings serialize integration from the base check through merge.
		// Polling stays available while they wait or perform remote I/O.
		e.turn.Unlock()
		e.integration.Lock()
		defer e.integration.Unlock()
		e.turn.Lock()
	}
	base, updated, err := e.syncTarget(ctx, r, s, branch, target)
	if err != nil || updated {
		return err
	}
	ok, err := e.checkDuringStep(ctx, r, s, base)
	if err != nil || !ok {
		return err
	}
	m, err := e.currentMR(ctx, r, branch, target)
	if err != nil || m.State == "merged" {
		return err
	}
	if m.Head != r.Head {
		return e.followCandidate(ctx, r, s, m)
	}
	current, err := e.targetCommit(ctx, r, target)
	if err != nil || current != base {
		return err // The next cycle verifies the new pair.
	}
	if r.Family == 0 {
		notes, err := stepIO(e, r, func() ([]issues.Note, error) {
			return e.Forge.NotesFor(ctx, pid, iid)
		})
		if err != nil {
			return fmt.Errorf("%w: %w", errMRSync, err)
		}
		for _, n := range notes {
			r.NoteCursor = max(r.NoteCursor, n.ID)
		}
	}
	e.promoting[r.ID] = m.Head
	defer delete(e.promoting, r.ID)
	if err := e.setDraft(ctx, r, m, false); err != nil {
		return err
	}
	if r.Family > 0 {
		mergeErr := e.stepWrite(r, func() error {
			return e.Forge.MergeChild(ctx, pid, m.ID, int64(r.Family), r.Head, s.Policy.Target)
		})
		confirmed, err := e.currentMR(ctx, r, branch, target)
		if err != nil || confirmed.State == "merged" {
			return errors.Join(mergeErr, err)
		}
		if confirmed.Head != r.Head {
			return e.followCandidate(ctx, r, s, confirmed)
		}
		if mergeErr == nil {
			return fmt.Errorf("%w: child merge was not confirmed", errMRSync)
		}
		if errors.Is(mergeErr, issues.ErrChildMergeRetry) {
			mergeErr = fmt.Errorf("%w: %w", errMRSync, mergeErr)
		}
		return fmt.Errorf("child merge: %w", mergeErr)
	}
	if err = e.stepWrite(r, func() error {
		return e.Forge.Labels(ctx, pid, iid, issues.ReadyToMerge, []string{issues.Running, issues.Ready, issues.NeedsInput})
	}); err != nil {
		return fmt.Errorf("%w: %w", errMRSync, err)
	}
	confirmed, err := e.currentMR(ctx, r, branch, target)
	if err != nil || confirmed.State == "merged" {
		return err
	}
	if confirmed.Head != r.Head {
		if err := e.followCandidate(ctx, r, s, confirmed); err != nil {
			return err
		}
		if err := e.stepWrite(r, func() error {
			return e.Forge.Labels(ctx, pid, iid, issues.Running, []string{issues.ReadyToMerge})
		}); err != nil {
			return fmt.Errorf("%w: %w", errMRSync, err)
		}
		return nil
	}
	if confirmed.Draft {
		return fmt.Errorf("%w: MR !%d returned to Draft", errMRSync, confirmed.ID)
	}
	r.Status = Ready
	r.MergeRequestURL = confirmed.URL
	r.Detail = confirmed.URL
	return r.Update(ctx, e.Store.Client)
}
func (e *Engine) targetCommit(ctx context.Context, r *model.Run, target string) (string, error) {
	dir := e.workspace(r)
	if _, err := e.stepGit(ctx, r, dir, "fetch", "origin", target); err != nil {
		return "", err
	}
	return command(ctx, dir, "git", "rev-parse", "FETCH_HEAD")
}

func (e *Engine) syncTarget(ctx context.Context, r *model.Run, s Snapshot, branch, target string) (string, bool, error) {
	base, err := e.targetCommit(ctx, r, target)
	if err != nil {
		return "", false, err
	}
	dir := e.workspace(r)
	ancestor, err := command(ctx, dir, "git", "merge-base", base, r.Head)
	if err != nil || ancestor == base {
		return base, false, err
	}
	if _, err = e.stepGit(ctx, r, dir, "merge", "--no-edit", base); err != nil {
		return "", false, fmt.Errorf("target branch advanced: %w", err)
	}
	r.Position = reviewStage(s) - 1
	r.Status = publishing
	if err := r.Update(ctx, e.Store.Client); err != nil {
		return "", false, err
	}
	return base, true, e.publishDeveloper(ctx, r, s, branch, target)
}

// A changed candidate goes to review before CI, including workflows without
// an explicit review stage.
func reviewStage(s Snapshot) int {
	for i, name := range s.Policy.Workflow {
		if s.Policy.Roles[name].Kind == "reviewer" {
			return i
		}
	}
	if ci := s.Policy.Index("ci"); ci >= 0 {
		return ci
	}
	return len(s.Policy.Workflow)
}

func (e *Engine) waitForAnswer(ctx context.Context, r *model.Run, message string) error {
	pid, iid := int64(r.ProjectID), int64(r.IssueID)
	marker := fmt.Sprintf("<!-- gomlin-question:%d:%d:%d:%d -->", r.ID, r.Position, r.Rounds, r.NoteCursor)
	notes, err := stepIO(e, r, func() ([]issues.Note, error) {
		return e.Forge.NotesFor(ctx, pid, iid)
	})
	if err != nil {
		return err
	}
	var note int64
	for _, n := range notes {
		if !n.System && strings.HasSuffix(n.Body, marker) {
			note = n.ID
			message = strings.TrimSpace(strings.TrimSuffix(n.Body, marker))
			break
		}
	}
	if note == 0 {
		note, err = stepIO(e, r, func() (int64, error) {
			return e.Forge.Comment(ctx, pid, iid, message+"\n\n"+marker)
		})
	}
	if err != nil {
		return err
	}
	r.Status = Waiting
	r.NoteCursor = note
	r.Detail = message
	if err = r.Update(ctx, e.Store.Client); err != nil {
		return err
	}
	return e.stepWrite(r, func() error {
		return e.Forge.Labels(ctx, pid, iid, issues.NeedsInput, []string{issues.Running, issues.Ready})
	})
}

func (e *Engine) currentMR(ctx context.Context, r *model.Run, branch, target string) (issues.MR, error) {
	m, err := stepIO(e, r, func() (issues.MR, error) {
		return e.Forge.GetMR(ctx, int64(r.ProjectID), int64(r.MergeRequest))
	})
	if err != nil {
		return m, fmt.Errorf("%w: %w", errMRSync, err)
	}
	if m.State == "merged" && m.Target == target {
		e.pendingOutcomes[r.ID] = providerOutcome{status: Merged, detail: m.URL, mrURL: m.URL}
		return m, nil
	}
	if m.State == "closed" {
		e.pendingOutcomes[r.ID] = closedMR(m)
		return m, errProviderOutcome
	}
	if m.Source != branch || m.Target != target || m.State != "opened" {
		e.pendingOutcomes[r.ID] = mismatchedMR(m, branch, target)
		return m, errProviderOutcome
	}
	return m, nil
}

func (e *Engine) setDraft(ctx context.Context, r *model.Run, m issues.MR, draft bool) error {
	if draft && m.Draft {
		return nil
	}
	if err := e.stepWrite(r, func() error {
		return e.Forge.SetMRDraft(ctx, int64(r.ProjectID), m, draft)
	}); err != nil {
		return fmt.Errorf("%w: %w", errMRSync, err)
	}
	return nil
}

func (e *Engine) followCandidate(ctx context.Context, r *model.Run, s Snapshot, m issues.MR) error {
	if err := e.setDraft(ctx, r, m, true); err != nil {
		return err
	}
	dir := e.workspace(r)
	if _, err := e.stepGit(ctx, r, dir, "fetch", "origin", "refs/heads/"+m.Source); err != nil {
		return fmt.Errorf("%w: %w", errMRSync, err)
	}
	head, err := command(ctx, dir, "git", "rev-parse", "FETCH_HEAD")
	if err != nil || head != m.Head {
		return fmt.Errorf("%w: source branch changed during fetch", errMRSync)
	}
	local, err := command(ctx, dir, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if local != r.Head && local != head {
		return fmt.Errorf("%w: checkout has unpublished commits", errMRSync)
	}
	dirty, err := command(ctx, dir, "git", "status", "--porcelain")
	if err != nil {
		return err
	}
	if dirty != "" {
		return fmt.Errorf("%w: checkout has uncommitted changes", errMRSync)
	}
	if _, err := e.stepGit(ctx, r, dir, "reset", "--keep", head); err != nil {
		return err
	}
	r.Head, r.Base, r.VerifiedTarget = head, "", nil
	r.Position = min(r.Position, recheckPosition(s))
	r.Detail = "Merge request head changed. Synchronized the checkout."
	return r.Update(ctx, e.Store.Client)
}

func (e *Engine) publishDeveloper(ctx context.Context, r *model.Run, s Snapshot, branch, target string) error {
	if err := e.ensureMR(ctx, r, s, branch, target); err != nil {
		return err
	}
	review, err := readReview(r)
	if err != nil {
		return err
	}
	r.Position++
	if review.Commit != "" && (r.Head != review.Commit || review.OperatorChange != "" || len(review.open()) > 0) {
		r.Position = reviewStage(s)
	}
	r.Status = Running
	r.Detail = ""
	return r.Update(ctx, e.Store.Client)
}

func (e *Engine) checkReviewHead(ctx context.Context, r *model.Run) error {
	dir := e.workspace(r)
	head, err := command(ctx, dir, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	dirty, err := command(ctx, dir, "git", "status", "--porcelain")
	if err != nil {
		return err
	}
	if r.Head == "" || head != r.Head || dirty != "" {
		return fmt.Errorf("%w: review requires a clean checkout at the published candidate", errDecision)
	}
	return nil
}

func (e *Engine) finishReview(ctx context.Context, r *model.Run, review reviewRecord) error {
	review.Stage = new(r.Position)
	if id := review.pending(); id != "" {
		if !review.AwaitingDecision {
			review.AwaitingDecision = true
			review.save(r)
			if err := r.Update(ctx, e.Store.Client); err != nil {
				return err
			}
		}
		for _, f := range review.Findings {
			if f.ID == id {
				return e.waitForAnswer(ctx, r, fmt.Sprintf("Finding %s was missed in an earlier review and affects acceptance criterion %d. %s\nReply with approve %s or decline %s.", id, f.Criterion, f.Description, id, id))
			}
		}
	}
	review.AwaitingDecision = false
	r.Feedback = review.Summary
	if len(review.open()) > 0 {
		review.save(r)
		return fmt.Errorf("%w: %s", errReviewBlockers, review.Summary)
	}
	review.OperatorChange = ""
	review.save(r)
	r.Position++
	r.Detail = ""
	return r.Update(ctx, e.Store.Client)
}

func (e *Engine) ensureMR(ctx context.Context, r *model.Run, s Snapshot, branch, target string) error {
	dir := e.workspace(r)
	head, err := stepIO(e, r, func() (string, error) {
		return prepareCommit(ctx, dir, branch, r.IssueID)
	})
	if err != nil {
		return err
	}
	if r.MergeRequest == 0 {
		m, err := stepIO(e, r, func() (issues.MR, error) {
			return e.Forge.FindOpenMR(ctx, int64(r.ProjectID), branch, target)
		})
		if err != nil && !errors.Is(err, issues.ErrMRTarget) {
			return fmt.Errorf("%w: %w", errMRSync, err)
		}
		if m.ID != 0 {
			r.MergeRequest = int(m.ID)
			r.MergeRequestURL = m.URL
			if m.Source != branch || m.Target != target {
				e.pendingOutcomes[r.ID] = mismatchedMR(m, branch, target)
				return errProviderOutcome
			}
			if err := r.Update(ctx, e.Store.Client); err != nil {
				return err
			}
		}
	}
	if r.MergeRequest > 0 {
		m, err := e.currentMR(ctx, r, branch, target)
		if err != nil {
			return err
		}
		if m.State == "merged" {
			return errProviderOutcome
		}
		if err := e.setDraft(ctx, r, m, true); err != nil {
			return err
		}
	}
	if _, err = e.stepGit(ctx, r, dir, "push", "origin", "HEAD:refs/heads/"+branch); err != nil {
		return err
	}
	if r.MergeRequest > 0 {
		r.Head = head
		return r.Update(ctx, e.Store.Client)
	}
	body := fmt.Sprintf("Related to #%d", r.IssueID)
	if r.Family == 0 && target == s.DefaultBranch {
		body = fmt.Sprintf("Closes #%d", r.IssueID)
	}
	m, err := stepIO(e, r, func() (issues.MR, error) {
		return e.Forge.EnsureMR(ctx, int64(r.ProjectID), branch, target, "feat: "+r.Title, body)
	})
	if errors.Is(err, issues.ErrMRTarget) {
		r.MergeRequest = int(m.ID)
		e.pendingOutcomes[r.ID] = mismatchedMR(m, branch, target)
		return errProviderOutcome
	}
	if err != nil {
		var login interface{ AuthenticationRequired() bool }
		if errors.As(err, &login) && login.AuthenticationRequired() {
			return err
		}
		return fmt.Errorf("%w: %w", errMRSync, err)
	}
	r.MergeRequest = int(m.ID)
	r.MergeRequestURL = m.URL
	r.Head = head
	if err := r.Update(ctx, e.Store.Client); err != nil {
		return err
	}
	return e.setDraft(ctx, r, m, true)
}

// stepIO brackets one operation. A poll may finish while it is in flight.
// The next operation can start only after the worker checks that outcome.
func stepIO[T any](e *Engine, r *model.Run, work func() (T, error)) (T, error) {
	if _, pending := e.pendingOutcomes[r.ID]; pending {
		var zero T
		return zero, errProviderOutcome
	}
	e.turn.Unlock()
	value, err := work()
	e.turn.Lock()
	if _, pending := e.pendingOutcomes[r.ID]; pending {
		return value, errProviderOutcome
	}
	return value, err
}

func (e *Engine) stepWrite(r *model.Run, work func() error) error {
	_, err := stepIO(e, r, func() (struct{}, error) {
		return struct{}{}, work()
	})
	return err
}

func (e *Engine) stepGit(ctx context.Context, r *model.Run, dir string, args ...string) (string, error) {
	return stepIO(e, r, func() (string, error) {
		return command(ctx, dir, append([]string{"git"}, args...)...)
	})
}

func (e *Engine) checkDuringStep(ctx context.Context, r *model.Run, s Snapshot, base string) (bool, error) {
	return stepIO(e, r, func() (bool, error) { return e.check(ctx, r, s, base) })
}

func (e *Engine) check(ctx context.Context, r *model.Run, s Snapshot, base string) (bool, error) {
	dir := e.workspace(r)
	head, err := command(ctx, dir, "git", "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	if head != r.Head {
		return false, errors.New("checkout HEAD does not match the proposed commit")
	}
	if r.Base != head || r.VerifiedTarget == nil || *r.VerifiedTarget != base {
		if _, err = command(ctx, dir, "/bin/sh", "-c", s.Policy.Verify); err != nil {
			return false, fmt.Errorf("verify_command failed: %w", err)
		}
		dirty, x := command(ctx, dir, "git", "status", "--porcelain")
		if x != nil {
			return false, x
		}
		if dirty != "" {
			return false, errors.New("verification changed the checkout")
		}
		checkedHead, x := command(ctx, dir, "git", "rev-parse", "HEAD")
		if x != nil {
			return false, x
		}
		if checkedHead != head {
			return false, errors.New("verification changed the checkout HEAD")
		}
		r.Base = head
		r.VerifiedTarget = new(base)
		if x = r.Update(ctx, e.Store.Client); x != nil {
			return false, x
		}
	}
	if slices.Contains(s.Policy.Workflow, "ci") {
		status, x := e.Forge.PipelineState(ctx, int64(r.ProjectID), int64(r.MergeRequest), head)
		if x != nil {
			return false, x
		}
		switch status {
		case "success":
			return true, nil
		case "failed", "canceled", "skipped":
			return false, fmt.Errorf("merge request pipeline %s for %s", status, head)
		default:
			r.Detail = "Waiting for CI on " + head
			return false, r.Update(ctx, e.Store.Client)
		}
	}
	return true, nil
}
