package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

type GitLabConnection struct {
	URL       string `koanf:"url"`
	Group     string `koanf:"group"`
	TokenFile string `koanf:"token_file"`
}

type Account struct {
	Provider  string `koanf:"provider"`
	URL       string `koanf:"url"`
	Group     string `koanf:"group"`
	TokenFile string `koanf:"token_file"`
}

var accountName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// The empty account name belongs to the original GitLab connection.
func (c Config) Connections() map[string]Account {
	all := make(map[string]Account, len(c.Accounts)+1)
	for name, a := range c.Accounts {
		if a.Provider == "github" && a.URL == "" {
			a.URL = "https://github.com"
		}
		a.URL = canonicalInstance(a.URL)
		all[name] = a
	}
	if c.GitLab != (GitLabConnection{}) {
		a := c.GitLab
		all[""] = Account{"gitlab", canonicalInstance(a.URL), a.Group, a.TokenFile}
	}
	return all
}

func canonicalInstance(raw string) string {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return raw
	}
	u.Host = strings.ToLower(u.Host)
	if u.Port() == "443" {
		u.Host = strings.TrimSuffix(u.Host, ":443")
	}
	return u.String()
}

func (c Config) checkAccounts() error {
	all := c.Connections()
	if len(all) == 0 {
		return errors.New("configure gitlab or at least one named account")
	}
	for name := range c.Accounts {
		if !accountName.MatchString(name) {
			return fmt.Errorf("invalid account name %q", name)
		}
	}
	for name, a := range all {
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && path.Clean(u.Path) != u.Path) || !filepath.IsAbs(a.TokenFile) {
			return fmt.Errorf("account %q requires an HTTPS instance URL and absolute token_file", name)
		}
		switch a.Provider {
		case "github":
			if !accountName.MatchString(a.Group) || u.Path != "" {
				return fmt.Errorf("account %q requires a GitHub organization and instance origin", name)
			}
		case "gitlab":
			if !repoPath.MatchString(a.Group + "/project") {
				return fmt.Errorf("account %q requires a GitLab group path", name)
			}
		default:
			return fmt.Errorf("account %q has unknown provider %q", name, a.Provider)
		}
		for other, b := range all {
			if name >= other || a.Provider != b.Provider || !strings.EqualFold(a.URL, b.URL) {
				continue
			}
			x, y := strings.ToLower(a.Group)+"/", strings.ToLower(b.Group)+"/"
			if strings.HasPrefix(x, y) || strings.HasPrefix(y, x) {
				return fmt.Errorf("accounts %q and %q have overlapping groups", name, other)
			}
		}
	}
	return nil
}
