package config

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

type SkillSource struct {
	Repository string `koanf:"repository"`
	Ref        string `koanf:"ref"`
}
type WorkerTask struct {
	Workflow    []string `koanf:"workflow"`
	Instruction string   `koanf:"instruction"`
	Connector   []string `koanf:"connector"`
	BatchSize   int      `koanf:"batch_size"`
}

const (
	Clarify = "clarify_ticket"
	Draft   = "draft_tickets"
	Repair  = "choose_repair_role"
)

func validPath(s string) bool {
	return fs.ValidPath(s) && s != "." && !strings.ContainsAny(s, "\\\x00\r\n")
}
func SingleName(s string) bool { return validPath(s) && !strings.Contains(s, "/") }
func (c Config) checkSources() error {
	for alias, src := range c.SkillSources {
		if !SingleName(alias) || alias == "project" || src.Repository == "" || src.Ref == "" || strings.HasPrefix(src.Repository, "-") || strings.HasPrefix(src.Ref, "-") {
			return fmt.Errorf("invalid skill source %q", alias)
		}
	}
	for name, t := range c.WorkerTasks {
		if !SingleName(name) || name == Clarify || name == Draft || name == Repair || len(t.Workflow) == 0 || strings.TrimSpace(t.Instruction) == "" || t.BatchSize < 0 || t.BatchSize > 100 || (len(t.Connector) > 0 && !filepath.IsAbs(t.Connector[0])) {
			return fmt.Errorf("invalid worker task %q", name)
		}
		for _, role := range t.Workflow {
			if c.Policy.Roles[role].Kind != "worker" {
				return fmt.Errorf("worker task %q requires worker role %q", name, role)
			}
		}
	}
	return nil
}
func (r Role) ForTask(task string) Role {
	if list, ok := r.SkillsByTask[task]; ok {
		r.Skills = list
	}
	return r
}

// Names collects the skills this policy can use, including recovery and manual tasks.
func (p Policy) SkillNames() map[string]bool {
	out := map[string]bool{}
	for _, r := range p.Roles {
		for _, s := range r.Skills {
			out[s] = true
		}
		for _, list := range r.SkillsByTask {
			for _, s := range list {
				out[s] = true
			}
		}
	}
	return out
}
