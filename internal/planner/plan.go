// Package planner describes a proposed issue graph independently of its tracker.
package planner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/gomnium/gomlin/internal/domain"
)

type Ticket struct {
	Title     string              `json:"title"`
	Body      string              `json:"body"`
	DependsOn []domain.Dependency `json:"depends_on,omitempty"`
}

type Task struct {
	Ticket
	Key string `json:"key"`
}

type Plan struct {
	Ticket
	Tasks []Task `json:"tasks,omitempty"`
}

const ProposalPrompt = `Use the configured skills to prepare a ticket preview. If a decision is open, ask it in Markdown and wait for the answer. Once ready, return the ticket as one JSON object in a final fenced block labeled gomlin-ticket. A short explanation may precede the block. Never substitute a message saying the preview is ready.
The object is {"title":"...","body":"...","tasks":[{"key":"one","title":"...","body":"...","depends_on":[]},{"key":"two","title":"...","body":"...","depends_on":[{"issue":"one","required_state":"merged"}]}]}.
Omit tasks for a single executable ticket. With tasks, the top-level ticket tracks them. Each dependency names another task key or a real existing issue reference such as #42 or group/project#42. Set required_state to merged for implementation or closed for a decision. A standalone ticket may also have existing prerequisites. Put dependencies on the executable tickets.
Give each executable ticket a Markdown section titled Acceptance criteria. Use a numbered list starting at 1 and give each criterion an observable pass or fail outcome. Use plain Markdown. Gomlin supplies issue links, scheduling metadata and labels after the operator approves.`

func Parse(text string) (Plan, error) {
	var p Plan
	text = strings.TrimSpace(text)
	for _, open := range []string{"```json\n", "```\n"} {
		if strings.HasPrefix(text, open) && strings.HasSuffix(text, "\n```") {
			text = strings.TrimSuffix(strings.TrimPrefix(text, open), "\n```")
			break
		}
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Plan{}, fmt.Errorf("invalid ticket preview: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return Plan{}, errors.New("expected one ticket preview")
	}
	_, err := p.Order()
	return p, err
}

// ReadReply splits a single proposal from conversational text. In particular,
// an ACP adapter can glue its commentary directly to the first fence.
func ReadReply(text string) (string, *Plan, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	var plan *Plan
	var first, last int
	record := func(start, end int, raw string) error {
		if plan != nil {
			return errors.New("expected one ticket preview")
		}
		p, err := Parse(raw)
		if err == nil {
			plan = &p
			first = start
			last = end
		}
		return err
	}
	cursor := 0
	for cursor < len(text) {
		match := fenceOpen.FindStringSubmatchIndex(text[cursor:])
		end := len(text)
		if match != nil {
			end = cursor + match[0]
		}
		if err := scanTicketObjects(text[cursor:end], cursor, record); err != nil {
			return "", nil, err
		}
		if match == nil {
			break
		}
		delimiter := text[cursor+match[2] : cursor+match[3]]
		tag := strings.ToLower(text[cursor+match[4] : cursor+match[5]])
		body := cursor + match[1]
		rest := text[body:]
		next := body
		payloadEnd := len(text)
		closed := false
		for len(rest) > 0 {
			line, tail, more := strings.Cut(rest, "\n")
			next += len(line)
			mark := strings.TrimSpace(line)
			if len(mark) >= len(delimiter) && strings.Trim(mark, delimiter[:1]) == "" {
				closed = true
				payloadEnd = next - len(line)
				break
			}
			if !more {
				break
			}
			next++
			rest = tail
		}
		payload := strings.TrimSpace(text[body:payloadEnd])
		if tag == "gomlin-ticket" || ((tag == "" || tag == "json") && strings.HasPrefix(payload, "{") && ticketField.MatchString(payload)) {
			if !closed {
				return "", nil, errors.New("incomplete ticket preview; ask the planner to correct the draft")
			}
			if err := record(end, next, payload); err != nil {
				return "", nil, err
			}
		}
		cursor = next
	}
	if plan == nil {
		return text, nil, nil
	}
	before, after := strings.TrimSpace(text[:first]), strings.TrimSpace(text[last:])
	if after != "" {
		return strings.TrimSpace(before + "\n\n" + after), nil, nil
	}
	if err := plan.validateCriteria(); err != nil {
		return "", nil, err
	}
	return before, plan, nil
}

var fenceOpen = regexp.MustCompile("(`{3,}|~{3,})[ \\t]*([a-zA-Z0-9_+.-]*)[ \\t]*\n")

// Only consider complete outer objects. An inner task cannot stand in for
// a broken plan, and braces or brackets inside JSON strings are ordinary text.
func scanTicketObjects(text string, offset int, record func(int, int, string) error) error {
	start, depth := 0, 0
	quoted, escaped := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if depth == 0 {
			if c != '{' && c != '[' {
				continue
			}
			start = i
		}
		if quoted {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 && text[start] == '{' {
				raw := text[start : i+1]
				if !ticketField.MatchString(raw) {
					continue
				}
				var keys map[string]json.RawMessage
				if err := json.Unmarshal([]byte(raw), &keys); err != nil {
					return errors.New("invalid ticket JSON; ask the planner to correct the draft")
				}
				if keys["title"] != nil || keys["body"] != nil || keys["tasks"] != nil || keys["depends_on"] != nil {
					if err := record(offset+start, offset+i+1, raw); err != nil {
						return err
					}
				}
			}
		}
	}
	if depth != 0 && ticketField.MatchString(text[start:]) {
		return errors.New("incomplete ticket preview; ask the planner to correct the draft")
	}
	return nil
}

var ticketField = regexp.MustCompile(`"(?:title|body|tasks|depends_on)"\s*:`)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
var quickAction = regexp.MustCompile(`(?m)^[\t ]*/[a-zA-Z][a-zA-Z0-9_-]*(?:[\t ]|$)`)

func (t Ticket) validate() error {
	if strings.TrimSpace(t.Title) == "" || len(t.Title) > 255 || strings.IndexFunc(t.Title, unicode.IsControl) >= 0 {
		return errors.New("use a single-line title of 1–255 bytes")
	}
	if strings.TrimSpace(t.Body) == "" || len(t.Body) > 64<<10 {
		return errors.New("provide a ticket body up to 64 KiB")
	}
	if strings.IndexFunc(t.Body, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 || quickAction.MatchString(t.Body) || strings.Contains(t.Body, "<!-- gomlin-plan:") {
		return errors.New("ticket text contains control characters, tracker commands or reserved markers")
	}
	seen := map[string]bool{}
	for _, d := range t.DependsOn {
		if seen[d.Issue] {
			return fmt.Errorf("repeated prerequisite %q", d.Issue)
		}
		seen[d.Issue] = true
		if d.RequiredState != "merged" && d.RequiredState != "closed" {
			return fmt.Errorf("prerequisite %q needs state merged or closed", d.Issue)
		}
		if !keyPattern.MatchString(d.Issue) {
			if _, _, err := d.Reference(); err != nil {
				return err
			}
		}
	}
	if existing, err := domain.ReadIssuePlan(t.Body); err != nil || existing != nil {
		return errors.New("leave the Gomlin scheduling block to the publisher")
	}
	// A fence left open in prose must not swallow the real scheduling block.
	test := t.Body + "\n\n" + declaration("executable", nil)
	got, err := domain.ReadIssuePlan(test)
	if err != nil || got == nil || got.Execution != "executable" || len(got.DependsOn) != 0 {
		return errors.New("close Markdown fences and leave Gomlin scheduling YAML to the publisher")
	}
	return nil
}

// Order returns prerequisites first, preserving the proposed order for ties.
func (p Plan) Order() ([]Task, error) {
	if err := p.Ticket.validate(); err != nil {
		return nil, err
	}
	if len(p.Tasks) > 32 {
		return nil, errors.New("a preview may contain at most 32 tasks")
	}
	if len(p.Tasks) > 0 && len(p.DependsOn) > 0 {
		return nil, errors.New("place dependencies on executable tasks")
	}
	for _, d := range p.DependsOn {
		if _, _, err := d.Reference(); err != nil {
			return nil, err
		}
	}
	byKey := map[string]Task{}
	for _, t := range p.Tasks {
		if !keyPattern.MatchString(t.Key) || t.Key == "root" {
			return nil, fmt.Errorf("invalid task key %q", t.Key)
		}
		if _, ok := byKey[t.Key]; ok {
			return nil, fmt.Errorf("duplicate task key %q", t.Key)
		}
		if err := t.Ticket.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", t.Key, err)
		}
		byKey[t.Key] = t
	}
	var sorted []Task
	state := map[string]int{}
	var visit func(string) error
	visit = func(k string) error {
		t, ok := byKey[k]
		if !ok {
			return fmt.Errorf("unknown dependency %q", k)
		}
		switch state[k] {
		case 1:
			return fmt.Errorf("dependency cycle at %s", k)
		case 2:
			return nil
		}
		state[k] = 1
		for _, d := range t.DependsOn {
			if keyPattern.MatchString(d.Issue) {
				if err := visit(d.Issue); err != nil {
					return err
				}
			}
		}
		state[k] = 2
		sorted = append(sorted, t)
		return nil
	}
	for _, t := range p.Tasks {
		if err := visit(t.Key); err != nil {
			return nil, err
		}
	}
	return sorted, nil
}

func declaration(mode string, refs []domain.Dependency) string {
	var b strings.Builder
	fmt.Fprintf(&b, "```yaml\ngomlin:\n  execution: %s\n", mode)
	if len(refs) > 0 {
		b.WriteString("  depends_on:\n")
		for _, r := range refs {
			fmt.Fprintf(&b, "    - issue: %q\n      required_state: %s\n", r.Issue, r.RequiredState)
		}
	}
	return b.String() + "```"
}

func (p Plan) Preview() string {
	return p.Title + "\n\n" + p.PreviewBody()
}

func (p Plan) PreviewBody() string {
	var b strings.Builder
	body := func(t Ticket) {
		b.WriteString(t.Body)
		for _, d := range t.DependsOn {
			fmt.Fprintf(&b, "\n\nRequires %s (%s)", d.Issue, d.RequiredState)
		}
	}
	body(p.Ticket)
	for _, t := range p.Tasks {
		fmt.Fprintf(&b, "\n\n### [%s] %s\n\n", t.Key, t.Title)
		body(t.Ticket)
	}
	return b.String()
}
