package issues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gomnium/gomlin/internal/config"
)

type Project struct {
	Account        string            `json:"account,omitempty"`
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Branch         string            `json:"default_branch"`
	Skills         map[string]string `json:"-"`
	Clone          string            `json:"-"`
	Policy         config.Policy     `json:"-"`
	IssueURLPrefix string            `json:"-"`
	MRURLPrefix    string            `json:"-"`
}

// ReferenceURL appends a positive provider reference number to a URL prefix.
func ReferenceURL(prefix string, number int) string {
	if prefix == "" || number <= 0 {
		return ""
	}
	return prefix + strconv.Itoa(number)
}

// PartialDiscovery includes usable projects when some accounts failed to scan.
type PartialDiscovery struct{ Cause error }

func (e *PartialDiscovery) Error() string { return e.Cause.Error() }
func (e *PartialDiscovery) Unwrap() error { return e.Cause }
func (p Project) DisplayName() string {
	if p.Account == "" {
		return p.Name
	}
	return p.Account + " / " + p.Name
}

type Ticket struct {
	ID     int64    `json:"id"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	URL    string   `json:"url"`
	Labels []string `json:"labels"`
	State  string   `json:"state"`
}

func (t Ticket) IsOpenDraft() bool {
	if t.State != "opened" || !slices.Contains(t.Labels, Draft) {
		return false
	}
	for _, label := range t.Labels {
		switch label {
		case Ready, Running, ReadyToMerge, NeedsInput, Continue, Changes, Blocked:
			return false
		}
	}
	return true
}

// ErrNotFound indicates that the provider could not find a tracked issue or MR.
var ErrNotFound = errors.New("tracked item not found")

// ErrMRTarget indicates that FindOpenMR or EnsureMR found an open MR for the source
// branch with a different target. The lookup returns that MR with this error.
var ErrMRTarget = errors.New("existing MR targets another branch")

// ErrChildMergeRetry indicates that a transient provider failure interrupted MergeChild.
var ErrChildMergeRetry = errors.New("child merge temporarily unavailable")

type MR struct {
	ID                               int64
	Draft                            bool
	Head, Source, Target, State, URL string
}
type Note struct {
	ID     int64
	Body   string
	Author int64
	System bool
}
type Provider interface {
	EnsureBranch(context.Context, int64, string, string) error
	MergeChild(context.Context, int64, int64, int64, string, string) error
	ReopenTicket(context.Context, int64, int64) error
	CloseTicket(context.Context, int64, int64) error
	// ChildIssueReopened reports whether the issue was reopened since its linked MR merged.
	ChildIssueReopened(ctx context.Context, project, issue, mr int64) (bool, error)
	Link(context.Context, int64, int64, []int64) error
	FindMarker(context.Context, int64, string) (Ticket, bool, error)
	Check(context.Context) error
	Projects(context.Context, config.Config) ([]Project, error)
	Tickets(context.Context, int64, string) ([]Ticket, error)
	Ticket(context.Context, int64, int64) (Ticket, error)
	Save(context.Context, int64, int64, string, string, string) (Ticket, error)
	Labels(context.Context, int64, int64, string, []string) error
	Comment(context.Context, int64, int64, string) (int64, error)
	NotesFor(context.Context, int64, int64) ([]Note, error)
	FindOpenMR(context.Context, int64, string, string) (MR, error)
	EnsureMR(context.Context, int64, string, string, string, string) (MR, error)
	GetMR(context.Context, int64, int64) (MR, error)
	SetMRDraft(context.Context, int64, MR, bool) error
	PipelineState(context.Context, int64, int64, string) (string, error)
}

func ProjectSkills(policy config.Policy, read func(string) ([]byte, error)) (map[string]string, error) {
	local := map[string]string{}
	for name := range policy.SkillNames() {
		path := policy.ProjectSkills[name]
		if folder, ok := strings.CutPrefix(name, "project/"); ok {
			path = ".skills/" + folder + "/SKILL.md"
		}
		if path == "" {
			continue
		}
		content, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", name, err)
		}
		if strings.TrimSpace(string(content)) == "" {
			return nil, fmt.Errorf("empty skill %s", name)
		}
		local[name] = string(content)
	}
	return local, nil
}
