package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/gomnium/gomlin/internal/model"
)

var (
	errReviewBlockers = errors.New("review has open blockers")
	findingID         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

type unknownCriterion struct {
	finding string
	id      int
}

func (e unknownCriterion) Error() string {
	return fmt.Sprintf("%s: finding %q cites unknown criterion %d", errDecision, e.finding, e.id)
}

func (e unknownCriterion) Unwrap() error { return errDecision }

type existingFinding struct {
	id, status string
}

func (e existingFinding) Error() string {
	return fmt.Sprintf("%s: finding %q already exists (saved status: %s)", errDecision, e.id, e.status)
}

func (e existingFinding) Unwrap() error { return errDecision }

type invalidFindingResponse struct {
	id, reason string
}

func (e invalidFindingResponse) Error() string {
	return fmt.Sprintf("%s: response for finding %q: %s", errDecision, e.id, e.reason)
}

func (e invalidFindingResponse) Unwrap() error { return errDecision }

type reviewFinding struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Criterion   int    `json:"criterion,omitempty"`
	Regression  string `json:"regression,omitempty"`
	Description string `json:"description"`
	Status      string `json:"status,omitempty"`
	Decision    string `json:"decision,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
}

type findingResponse struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Evidence string `json:"evidence"`
}

type reviewRecord struct {
	AwaitingDecision bool              `json:"awaiting_decision,omitempty"`
	Stage            *int              `json:"stage,omitempty"`
	Commit           string            `json:"commit,omitempty"`
	Findings         []reviewFinding   `json:"findings,omitempty"`
	Responses        []findingResponse `json:"responses,omitempty"`
	OperatorChange   string            `json:"operator_change,omitempty"`
	LegacyFeedback   string            `json:"legacy_feedback,omitempty"`
	Summary          string            `json:"summary,omitempty"`
}

func readReview(r *model.Run) (reviewRecord, error) {
	var review reviewRecord
	if r.Review == nil {
		review.LegacyFeedback = r.Feedback
		return review, nil
	}
	err := json.Unmarshal([]byte(*r.Review), &review)
	return review, err
}

func (v reviewRecord) save(r *model.Run) {
	b, _ := json.Marshal(v)
	r.Review = new(string(b))
}

func (v reviewRecord) open() []reviewFinding {
	var open []reviewFinding
	for _, f := range v.Findings {
		if f.Status == "open" {
			open = append(open, f)
		}
	}
	return open
}

func (v reviewRecord) pending() string {
	for _, f := range v.Findings {
		if f.Status == "pending" {
			return f.ID
		}
	}
	return ""
}

func (v *reviewRecord) answer(text string) bool {
	pending := v.pending()
	choice, id, ok := strings.Cut(strings.TrimSpace(text), " ")
	if !ok || id != pending || (choice != "approve" && choice != "decline") {
		return false
	}
	for i := range v.Findings {
		f := &v.Findings[i]
		if f.ID == pending {
			f.Decision = choice
			f.Status = "open"
			if choice == "decline" {
				f.Status = "declined"
			}
			return true
		}
	}
	return false
}

func (v reviewRecord) prompt(kind, head, base string, criteria []string) string {
	open := v.open()
	var p strings.Builder
	if v.OperatorChange != "" {
		fmt.Fprintf(&p, "\nAdditional acceptance criterion %d from the operator. Implement or verify this request:\n%s\n", len(criteria)+1, v.OperatorChange)
	}
	if kind == "developer" && len(open) == 0 {
		return p.String()
	}
	if len(open) > 0 {
		encoded, _ := json.Marshal(open)
		fmt.Fprintf(&p, "\nOpen findings: %s\n", encoded)
	}
	if kind == "developer" {
		p.WriteString(`For a done decision include a responses array, one entry per open ID, using {"id":"ID","status":"fixed or unresolved","evidence":"fix and observable verification, or remaining failure"}.`)
		return p.String()
	}
	p.WriteString(v.citationGuide(criteria))
	if base != "" {
		fmt.Fprintf(&p, "\nFull review of candidate %s. Inspect the whole candidate using git diff %s %s and report all known blockers together.\n", head, base, head)
		if v.LegacyFeedback != "" {
			fmt.Fprintf(&p, "Earlier free-form feedback:\n%s\n", v.LegacyFeedback)
		}
	}
	if v.Commit != "" {
		if base == "" {
			fmt.Fprintf(&p, "\nFocused review of candidate %s. Check for regressions in the exact delta using git diff %s %s.\n", head, v.Commit, head)
		}
		p.WriteString("Verify the open findings and any new operator-requested behavior.\n")
		responses, _ := json.Marshal(v.Responses)
		fmt.Fprintf(&p, "Developer responses: %s\n", responses)
		for _, f := range v.Findings {
			if f.Status == "declined" {
				fmt.Fprintf(&p, "Operator declined %q (%s). Omit this failure while unchanged. If it passed at the last reviewed commit and the delta makes it fail again, report a blocker with the same ID and evidence of that regression.\n", f.ID, f.Description)
			}
		}
		p.WriteString(`Include a checks array with one entry for every open ID using {"id":"ID","status":"resolved or open","evidence":"observable verification"}. Report unrelated pre-existing bugs as follow_up. Report previously missed numbered acceptance failures in unchanged code as missed. Gomlin requests the operator decision after saving the review. Reuse IDs for known findings. A previously resolved finding may reopen if the delta reintroduces it. Use a new ID for a distinct failure.
`)
	}
	p.WriteString(`Report new findings in a findings array using {"id":"stable ID","kind":"blocker, missed, follow_up or suggestion","criterion":1,"regression":"regression introduced by this candidate or by the delta","description":"observable failure and where to see it"}. Supply the numbered criterion or describe the introduced regression for each blocker. A missed finding requires a numbered criterion. Report changes if there are blockers and done otherwise.`)
	return p.String()
}

func (v reviewRecord) citationGuide(criteria []string) string {
	var p strings.Builder
	p.WriteString("\nAllowed criterion IDs and text from the admitted ticket:\n")
	for i, criterion := range criteria {
		fmt.Fprintf(&p, "%d. %s\n", i+1, criterion)
	}
	if v.OperatorChange != "" {
		fmt.Fprintf(&p, "%d. %s (operator-added, unavailable for missed findings)\n", len(criteria)+1, v.OperatorChange)
	}
	if len(criteria) == 0 {
		if v.OperatorChange == "" {
			p.WriteString("None.\n")
		}
		p.WriteString("This ticket has no numbered ticket criteria. For a candidate-introduced regression, report a blocker, omit the criterion field, and describe observable evidence of what passed before and fails now in the regression field.\n")
	}
	return p.String()
}

const rejectedCorrection = "Invalid corrected review: "

func (e *Engine) completeReviewTurn(ctx context.Context, r *model.Run, review *reviewRecord, criteria []string, out *result, promptFinal func(context.Context, string) (string, error)) error {
	if out.Status == "needs_input" {
		return nil
	}
	if err := e.checkReviewHead(ctx, r); err != nil {
		return err
	}
	err := review.complete(r.Head, len(criteria), *out)
	var citation unknownCriterion
	var conflict existingFinding
	var invalidCheck invalidFindingResponse
	fixChecks := errors.As(err, &invalidCheck)
	if !fixChecks && !errors.As(err, &citation) && !errors.As(err, &conflict) {
		return err
	}
	e.turn.Lock()
	_, pending := e.pendingOutcomes[r.ID]
	e.turn.Unlock()
	if pending {
		return errProviderOutcome
	}
	initialError := err
	original, _ := json.Marshal(out)
	prompt := fmt.Sprintf("Correct the existing review decision for candidate %s. Validation failed: %s\n%s\nPrior decision: %s\nPreserve every finding ID, description, and evidence (including regression evidence), and keep the checks. Correct the citation using the allowed IDs, or omit it when the finding can stand without a criterion. Keep any genuine blocker.", r.Head, err, review.citationGuide(criteria), original)
	if fixChecks {
		open, _ := json.Marshal(review.open())
		prompt = fmt.Sprintf("Correct the existing review decision for candidate %s. Validation failed: %s\nSaved open findings: %s\nPrior decision: %s\nReturn exactly one checks entry for each saved open finding, with status open or resolved and observable evidence. Preserve the findings and their evidence, and keep each valid check unchanged. Keep any genuine blocker.", r.Head, err, open, original)
	}
	for _, finding := range out.Findings {
		i := slices.IndexFunc(review.Findings, func(saved reviewFinding) bool { return saved.ID == finding.ID })
		if i < 0 {
			continue
		}
		saved := review.Findings[i]
		switch saved.Status {
		case "open":
			prompt += fmt.Sprintf("\nFinding %q has saved status: open. Remove it from findings. Preserve its existing check if already supplied, or add one checks entry with status open or resolved and supporting evidence. The saved description and regression remain on the finding.", saved.ID)
		case "resolved":
			if r.Head == review.Commit {
				prompt += fmt.Sprintf("\nFinding %q has saved status: resolved on this candidate. Omit the duplicate to retain the saved resolution.", saved.ID)
				continue
			}
			prompt += fmt.Sprintf("\nFinding %q has saved status: resolved. Reopen it as a blocker only if this candidate introduced a regression. Describe observable regression evidence in the regression field. Otherwise omit the duplicate and retain the saved resolution.", saved.ID)
		}
	}
	reply, err := promptFinal(ctx, prompt+"\nReport your decision as a final JSON object with status done or changes.")
	if err == nil {
		err = e.checkReviewHead(ctx, r)
	}
	var corrected result
	if err == nil {
		err = decodeDecision(reply, &corrected)
	}
	if err == nil {
		err = review.validateCorrection(r.Head, *out, corrected, fixChecks)
	}
	if err == nil {
		err = review.complete(r.Head, len(criteria), corrected)
	}
	if err != nil {
		if !errors.Is(err, errDecision) {
			err = fmt.Errorf("%w: %w", errDecision, err)
		}
		return fmt.Errorf("%s%w (original reply: %v)", rejectedCorrection, err, initialError)
	}
	*out = corrected
	return nil
}

func (v reviewRecord) validateCorrection(head string, original, corrected result, fixChecks bool) error {
	remaining := slices.Clone(corrected.Findings)
	checkCount := len(original.Checks)
	converted := make(map[string]bool)
	for _, before := range original.Findings {
		i := slices.IndexFunc(v.Findings, func(saved reviewFinding) bool { return saved.ID == before.ID })
		if i >= 0 && v.Findings[i].Status == "open" {
			if !converted[before.ID] && !slices.ContainsFunc(original.Checks, func(check findingResponse) bool { return check.ID == before.ID }) {
				checkCount++
			}
			converted[before.ID] = true
			continue // complete requires exactly one evidenced check for this ID.
		}
		resolved := i >= 0 && v.Findings[i].Status == "resolved"
		j := slices.IndexFunc(remaining, func(after reviewFinding) bool { return after.ID == before.ID })
		if j < 0 && resolved && (head == v.Commit || strings.TrimSpace(before.Regression) == "") {
			continue // The saved resolution remains in the checkpoint.
		}
		if j < 0 {
			return fmt.Errorf("%w: correction must preserve the findings and checks", errDecision)
		}
		after := remaining[j]
		remaining = slices.Delete(remaining, j, j+1)
		sameKindAndRegression := after.Kind == before.Kind && after.Regression == before.Regression
		addedRegression := resolved && strings.TrimSpace(before.Regression) == "" &&
			after.Kind == "blocker" && strings.TrimSpace(after.Regression) != ""
		if after.Description != before.Description || after.Evidence != before.Evidence || (!sameKindAndRegression && !addedRegression) {
			return fmt.Errorf("%w: correction changed finding %q or its evidence", errDecision, before.ID)
		}
	}
	if corrected.Status == "needs_input" || len(remaining) != 0 || (!fixChecks && len(corrected.Checks) != checkCount) {
		return fmt.Errorf("%w: correction must preserve the findings and checks", errDecision)
	}
	open := v.open()
	preserved := make(map[string]bool)
	for _, check := range original.Checks {
		if fixChecks {
			if preserved[check.ID] || check.invalidReason("resolved", "open") != "" ||
				!slices.ContainsFunc(open, func(f reviewFinding) bool { return f.ID == check.ID }) {
				continue
			}
			preserved[check.ID] = true
		}
		if !slices.Contains(corrected.Checks, check) {
			return fmt.Errorf("%w: correction changed or removed check for finding %q", errDecision, check.ID)
		}
	}
	return nil
}

func (r findingResponse) invalidReason(resolved, unresolved string) string {
	switch {
	case r.Status != resolved && r.Status != unresolved:
		return "invalid status"
	case strings.TrimSpace(r.Evidence) == "":
		return "missing evidence"
	default:
		return ""
	}
}

func validateResponses(open []reviewFinding, responses []findingResponse, resolved, unresolved string) error {
	pending := make(map[string]bool, len(open))
	for _, f := range open {
		pending[f.ID] = true
	}
	for _, response := range responses {
		unchecked, isOpen := pending[response.ID]
		switch {
		case !isOpen:
			return invalidFindingResponse{response.ID, "ID not open"}
		case !unchecked:
			return invalidFindingResponse{response.ID, "duplicate check"}
		}
		if reason := response.invalidReason(resolved, unresolved); reason != "" {
			return invalidFindingResponse{response.ID, reason}
		}
		pending[response.ID] = false
	}
	for _, f := range open {
		if pending[f.ID] {
			return fmt.Errorf("%w: missing response for finding %q", errDecision, f.ID)
		}
	}
	return nil
}

func (v *reviewRecord) complete(head string, criteria int, out result) error {
	for _, finding := range out.Findings {
		i := slices.IndexFunc(v.Findings, func(saved reviewFinding) bool { return saved.ID == finding.ID })
		if i < 0 {
			continue
		}
		saved := v.Findings[i]
		if saved.Status == "open" || (saved.Status == "resolved" &&
			(head == v.Commit || finding.Kind != "blocker" || strings.TrimSpace(finding.Regression) == "")) {
			return existingFinding{saved.ID, saved.Status}
		}
	}
	if err := validateResponses(v.open(), out.Checks, "resolved", "open"); err != nil {
		return err
	}
	if out.Status == "changes" && len(out.Findings) == 0 && len(out.Checks) == 0 {
		return fmt.Errorf("%w: changes requires structured findings", errDecision)
	}
	findings := slices.Clone(v.Findings)
	for _, check := range out.Checks {
		i := slices.IndexFunc(findings, func(f reviewFinding) bool { return f.ID == check.ID })
		findings[i].Status = check.Status
		findings[i].Evidence = check.Evidence
	}
	seen := make(map[string]bool)
	for _, f := range out.Findings {
		if !findingID.MatchString(f.ID) || seen[f.ID] || strings.TrimSpace(f.Description) == "" {
			return fmt.Errorf("%w: invalid or repeated finding %q", errDecision, f.ID)
		}
		seen[f.ID] = true
		i := slices.IndexFunc(findings, func(known reviewFinding) bool { return known.ID == f.ID })
		regression := f.Kind == "blocker" && strings.TrimSpace(f.Regression) != ""
		if i >= 0 {
			switch findings[i].Status {
			case "declined":
				if head == v.Commit || !regression {
					continue
				}
			case "recorded":
				if f.Kind == findings[i].Kind {
					continue
				}
			}
		}
		if f.Kind == "missed" && slices.ContainsFunc(findings, func(known reviewFinding) bool {
			return known.Status == "declined" && known.Criterion == f.Criterion && strings.EqualFold(strings.TrimSpace(known.Description), strings.TrimSpace(f.Description))
		}) {
			continue
		}
		if i >= 0 && (!regression || (findings[i].Status != "resolved" && findings[i].Status != "declined")) {
			return existingFinding{f.ID, findings[i].Status}
		}
		if f.Criterion < 0 || (f.Criterion > criteria && (v.OperatorChange == "" || f.Criterion != criteria+1 || f.Kind == "missed")) {
			return unknownCriterion{f.ID, f.Criterion}
		}
		f.Decision = ""
		switch f.Kind {
		case "blocker":
			if f.Criterion <= 0 && strings.TrimSpace(f.Regression) == "" {
				return fmt.Errorf("%w: blocker %q needs a numbered criterion or regression", errDecision, f.ID)
			}
			f.Status = "open"
		case "missed":
			if v.Commit == "" || f.Criterion <= 0 {
				return fmt.Errorf("%w: missed finding %q needs a focused review and numbered criterion", errDecision, f.ID)
			}
			f.Status = "pending"
		case "follow_up", "suggestion":
			f.Status = "recorded"
		default:
			return fmt.Errorf("%w: unrecognized finding kind %q", errDecision, f.Kind)
		}
		if i >= 0 {
			f.Decision = findings[i].Decision
			findings[i] = f
		} else {
			findings = append(findings, f)
		}
	}
	v.Commit = head
	v.Findings = findings
	v.Summary = out.Message
	return nil
}
