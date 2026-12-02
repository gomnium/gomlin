package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gomnium/gomlin/internal/pricing"
	gc "github.com/gomnium/gomnium/config"
	"github.com/gomnium/gomnium/config/koanf"
)

type Profile struct {
	Rates          map[string]pricing.Rates `json:"rates,omitempty" koanf:"rates"`
	Provider       string                   `json:"provider" koanf:"provider"`
	Command        []string                 `json:"command" koanf:"command"`
	ContextWarning int                      `json:"context_warning_tokens" koanf:"context_warning_tokens"`
}
type Role struct {
	Effort       string              `json:"reasoning_effort,omitempty" koanf:"reasoning_effort"`
	Kind         string              `json:"kind" koanf:"kind"`
	Agent        string              `json:"agent" koanf:"agent"`
	Model        string              `json:"model" koanf:"model"`
	SkillsByTask map[string][]string `json:"skills_by_task,omitempty" koanf:"skills_by_task"`
	Skills       []string            `json:"skills" koanf:"skills"`
}
type Policy struct {
	ManualOnly    bool                `json:"-" koanf:"-"`
	WorkerFlows   map[string][]string `json:"-" koanf:"-"`
	ProjectSkills map[string]string   `json:"-" koanf:"-"`
	Workflow      []string            `json:"workflow" koanf:"workflow"`
	Roles         map[string]Role     `json:"roles" koanf:"roles"`
	Planner       string              `json:"planner" koanf:"planner"`
	Lead          string              `json:"lead" koanf:"lead"`
	Verify        string              `json:"verify_command" koanf:"verify_command"`
	MaxTickets    int                 `json:"max_tickets" koanf:"max_tickets"`
	MaxRunners    int                 `json:"max_runners" koanf:"max_runners"`
	RepairLimit   *int                `json:"repair_limit" koanf:"repair_limit"`
	Target        string              `json:"target_branch" koanf:"target_branch"`
}
type Config struct {
	DeveloperAccess map[string]DeveloperAccess `koanf:"developer_access"`
	Source          string                     `koanf:"-"`
	Listen          string                     `koanf:"listen"`
	StateDir        string                     `koanf:"state_dir"`
	APITokenFile    string                     `koanf:"api_token_file"`
	GitLab          GitLabConnection           `koanf:"gitlab"`
	Accounts        map[string]Account         `koanf:"accounts"`
	PollSeconds     int                        `koanf:"poll_seconds"`
	MaxTickets      int                        `koanf:"max_tickets"`
	MaxRunners      int                        `koanf:"max_runners"`
	Profiles        map[string]Profile         `koanf:"profiles"`
	Skills          map[string]Skill           `koanf:"skills"`
	SkillSources    map[string]SkillSource     `koanf:"skill_sources"`
	WorkerTasks     map[string]WorkerTask      `koanf:"worker_tasks"`
	Policy          Policy                     `koanf:"policy"`
}
type Skill struct {
	Path       string `koanf:"path"`
	Repository string `koanf:"repository"`
	Ref        string `koanf:"ref"`
}

func Load(path string) (Config, error) {
	var c Config
	src, e := koanf.New(koanf.Options{Files: []koanf.File{{Path: path, Format: "json", MaxBytes: 1 << 20}}})
	if e != nil {
		return c, e
	}
	c, e = gc.Load[Config](src, nil)
	if e != nil {
		return c, e
	}
	host, _, e := net.SplitHostPort(c.Listen)
	if e != nil || !(host == "localhost" || net.ParseIP(host).IsLoopback()) {
		return c, errors.New("listen must specify a loopback host and port; use your HTTPS proxy for remote clients")
	}
	if !filepath.IsAbs(c.StateDir) || !filepath.IsAbs(c.APITokenFile) {
		return c, errors.New("state_dir and api_token_file require absolute paths")
	}
	if err := c.checkAccounts(); err != nil {
		return c, err
	}
	if c.MaxTickets < 1 || c.MaxRunners < 1 || c.PollSeconds < 1 {
		return c, errors.New("configure positive server ticket, runner and polling limits")
	}
	for name, p := range c.Profiles {
		for model, r := range p.Rates {
			if model == "" || r.Currency == "" || r.Input < 0 || r.Output < 0 || (r.CachedInput != nil && *r.CachedInput < 0) {
				return c, fmt.Errorf("invalid token rates for %s/%s", name, model)
			}
		}
		if name == "" || len(p.Command) == 0 || p.Command[0] == "" || p.Provider == "" || p.ContextWarning < 0 {
			return c, fmt.Errorf("invalid ACP profile %q", name)
		}
	}
	if err := c.checkDeveloperAccess(); err != nil {
		return c, err
	}
	for name, s := range c.Skills {
		if s.Repository == "" && !filepath.IsAbs(s.Path) || s.Repository != "" && (!filepath.IsLocal(s.Path) || s.Ref == "") {
			return c, fmt.Errorf("invalid skill %q", name)
		}
	}
	if err := c.checkSources(); err != nil {
		return c, err
	}
	c.Source = path
	return c, c.Check(c.Policy, false)
}
func (c Config) Check(p Policy, enrolled bool) error {
	if (len(p.Workflow) == 0 && !p.ManualOnly) || p.MaxTickets < 1 || p.MaxRunners < 1 || p.RepairLimit == nil || *p.RepairLimit < 0 {
		return errors.New("configure workflow, project limits and repair_limit")
	}
	if enrolled && !p.ManualOnly && (strings.TrimSpace(p.Verify) == "" || p.Target == "") {
		return errors.New("enrolled project requires verify_command and target_branch")
	}
	if p.Roles[p.Planner].Kind != "planner" {
		return errors.New("planner must name a configured planner role")
	}
	if p.Lead != "" && p.Roles[p.Lead].Agent == "" {
		return errors.New("lead must name a configured role")
	}
	for name, r := range p.Roles {
		if name == "ci" || r.Kind == "" || c.Profiles[r.Agent].Provider == "" {
			return fmt.Errorf("role %q has invalid kind or agent", name)
		}
		lists := [][]string{r.Skills}
		for task, list := range r.SkillsByTask {
			_, custom := c.WorkerTasks[task]
			if task != Clarify && task != Draft && task != Repair && !(custom && r.Kind == "worker") {
				return fmt.Errorf("role %q has unknown task %q", name, task)
			}
			lists = append(lists, list)
		}
		for _, list := range lists {
			for _, s := range list {
				alias, _, qualified := strings.Cut(s, "/")
				if qualified && validPath(s) {
					if _, known := c.SkillSources[alias]; known || enrolled && alias == "project" {
						continue
					}
				}
				if _, ok := c.Skills[s]; !ok {
					return fmt.Errorf("role %q references unknown skill %q", name, s)
				}
			}
		}
	}
	for _, name := range p.Workflow {
		if p.Roles[name].Kind == "worker" {
			return fmt.Errorf("use worker %q in worker_tasks", name)
		}
		if name != "ci" && p.Roles[name].Agent == "" {
			return fmt.Errorf("workflow references unknown role %q", name)
		}
	}
	return nil
}
func Secret(path string) (string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	s := strings.TrimSpace(string(b))
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return "", errors.New("invalid credential file")
	}
	return s, nil
}
func (p Policy) Developer() (string, bool) {
	for _, n := range p.Workflow {
		if p.Roles[n].Kind == "developer" {
			return n, true
		}
	}
	return "", false
}
func (p Policy) Index(name string) int { return slices.Index(p.Workflow, name) }
