package protocol

import (
	"github.com/gomnium/gomlin/internal/planner"
	"github.com/gomnium/gomlin/internal/pricing"
)

type LiveTurn struct {
	Role       string `json:"role"`
	Activity   string `json:"activity"`
	StartedAt  int64  `json:"started_at"`
	LastUpdate int64  `json:"last_update,omitempty"`
}

type Job struct {
	ProjectName    string          `json:"project_name,omitempty"`
	RepairLimit    *int            `json:"repair_limit,omitempty"`
	Live           *LiveTurn       `json:"live,omitempty"`
	Sessions       []pricing.Entry `json:"sessions"`
	Cost           pricing.Total   `json:"cost"`
	ID             int             `json:"id"`
	Project        int             `json:"project"`
	Issue          int             `json:"issue"`
	IssueURL       string          `json:"issue_url,omitempty"`
	Title          string          `json:"title"`
	Status         string          `json:"status"`
	Stage          string          `json:"stage"`
	Rounds         int             `json:"rounds"`
	Detail         string          `json:"detail"`
	MR             int             `json:"mr,omitempty"`
	MRURL          string          `json:"mr_url,omitempty"`
	Usage          pricing.Usage   `json:"usage"`
	CanRetryReview bool            `json:"can_retry_review,omitempty"`
}

const IssueUnavailable = "issue unavailable"

func (j Job) InHistory() bool {
	return j.Status == "merged" || j.Status == "closed" || j.Status == IssueUnavailable
}

func (j Job) NeedsAttention() bool {
	switch j.Status {
	case "needs input", "login required", "blocked":
		return true
	}
	return false
}

type Overview struct {
	MaxTickets      int    `json:"max_tickets"`
	MaxRunners      int    `json:"max_runners"`
	ReservedRunners int    `json:"reserved_runners"`
	Jobs            []Job  `json:"jobs"`
	Workers         int    `json:"workers"`
	Active          int    `json:"active"`
	Error           string `json:"error,omitempty"`
}
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type Conversation struct {
	ID        string        `json:"id"`
	Project   int64         `json:"project"`
	Draft     int64         `json:"draft,omitempty"`
	Input     string        `json:"input"`
	Messages  []Message     `json:"messages"`
	Preview   *planner.Plan `json:"preview,omitempty"`
	Busy      bool          `json:"busy"`
	Connected bool          `json:"connected"`
	Activity  string        `json:"activity"`
	Usage     pricing.Usage `json:"usage"`
	Error     string        `json:"error,omitempty"`
	Published string        `json:"published,omitempty"`
}

// SaveResult identifies the provider issue saved by the planner.
type SaveResult struct {
	URL   string `json:"url"`
	Issue int64  `json:"issue,omitempty"`
}
