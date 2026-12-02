package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Developer access is server policy, separate from the admitted workflow.
type DeveloperAccess struct {
	Network    bool        `koanf:"network"`
	ReadIssues bool        `koanf:"read_issues"`
	GitMirrors []GitMirror `koanf:"git_mirrors"`
}

type GitMirror struct {
	Account string `koanf:"account"`
	Source  string `koanf:"source"`
	Project string `koanf:"project"`
}

var repoPath = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*(/[a-zA-Z0-9][a-zA-Z0-9_.-]*)+$`)

func (c Config) checkDeveloperAccess() error {
	for name, a := range c.DeveloperAccess {
		if c.Profiles[name].Provider != "openai" {
			return fmt.Errorf("developer_access.%s requires a configured Codex ACP profile", name)
		}
		if !a.Network && (a.ReadIssues || len(a.GitMirrors) > 0) {
			return fmt.Errorf("developer_access.%s requires network for forge reads", name)
		}
		seen := make(map[string]bool)
		for _, m := range a.GitMirrors {
			connection, ok := c.Connections()[m.Account]
			key := m.Account + " " + m.Source
			u, err := url.Parse(m.Source)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
				m.Source != "https://"+u.Host+u.Path || !repoPath.MatchString(strings.TrimPrefix(u.Path, "/")) || strings.HasSuffix(u.Path, ".git") ||
				!repoPath.MatchString(m.Project) || !ok || !strings.HasPrefix(m.Project, connection.Group+"/") || strings.HasSuffix(m.Project, ".git") || seen[key] {
				return fmt.Errorf("invalid or duplicate Git mirror for developer_access.%s", name)
			}
			seen[key] = true
		}
	}
	return nil
}
