package gitlab

import "time"

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type Project struct {
	Description string `json:"description"`
	Permissions struct {
		ProjectAccess struct {
			AccessLevel int `json:"access_level"`
		} `json:"project_access"`
		GroupAccess struct {
			AccessLevel int `json:"access_level"`
		} `json:"group_access"`
	} `json:"permissions"`
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	DefaultBranch     string `json:"default_branch"`
	SSHURL            string `json:"ssh_url_to_repo"`
	HTTPURL           string `json:"http_url_to_repo"`
	WebURL            string `json:"web_url"`
	Visibility        string `json:"visibility"`
	Archived          bool   `json:"archived"`
}

// RepositoryFile contains bounded, decoded content and the immutable Git
// identities returned by the repository files API.
type RepositoryFile struct {
	Content  []byte
	BlobID   string
	CommitID string
}

type Issue struct {
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	IID         int64      `json:"iid"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	State       string     `json:"state"`
	Labels      []string   `json:"labels"`
	Author      User       `json:"author"`
	WebURL      string     `json:"web_url"`
	UpdatedAt   string     `json:"updated_at"`
}

type Note struct {
	CreatedAt time.Time `json:"created_at"`
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	Author    User      `json:"author"`
	System    bool      `json:"system"`
}

type Branch struct {
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
	Protected bool `json:"protected"`
}

type MergeRequest struct {
	ClosedAt        *time.Time `json:"closed_at,omitempty"`
	MergedAt        *time.Time `json:"merged_at,omitempty"`
	IID             int64      `json:"iid"`
	Title           string     `json:"title"`
	Draft           bool       `json:"draft"`
	Description     string     `json:"description"`
	State           string     `json:"state"`
	SourceProjectID int64      `json:"source_project_id"`
	SourceBranch    string     `json:"source_branch"`
	TargetBranch    string     `json:"target_branch"`
	SHA             string     `json:"sha"`
	WebURL          string     `json:"web_url"`
	MergeStatus     string     `json:"merge_status"`
}

type Pipeline struct {
	CreatedAt      *time.Time `json:"created_at"`
	StartedAt      *time.Time `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at"`
	QueuedDuration *float64   `json:"queued_duration"`
	Duration       *float64   `json:"duration"`
	ID             int64      `json:"id"`
	SHA            string     `json:"sha"`
	Status         string     `json:"status"`
	Source         string     `json:"source"`
	WebURL         string     `json:"web_url"`
}

// LabelEvent identifies the human action that requests continuation.
type LabelEvent struct {
	CreatedAt time.Time `json:"created_at"`
	ID        int64     `json:"id"`
	Action    string    `json:"action"`
	User      User      `json:"user"`
	Label     struct {
		Name string `json:"name"`
	} `json:"label"`
}
