package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

type ProjectSettings struct {
	WorkerTasks map[string]struct {
		Workflow []string `json:"workflow"`
	} `json:"worker_tasks"`
	Skills map[string]struct {
		Path string `json:"path"`
	} `json:"skills"`
	Version  int      `json:"version"`
	Enabled  *bool    `json:"enabled"`
	Workflow []string `json:"workflow"`
	Roles    map[string]struct {
		SkillsByTask map[string][]string `json:"skills_by_task"`
		Effort       *string             `json:"reasoning_effort"`
		Agent        *string             `json:"agent"`
		Kind         *string             `json:"kind"`
		Model        *string             `json:"model"`
		Skills       []string            `json:"skills"`
	} `json:"role_overrides"`
	Verify             *string `json:"verify_command"`
	Target             *string `json:"target_branch"`
	Planner            *string `json:"planner"`
	Lead               *string `json:"lead"`
	MaxTickets         *int    `json:"max_tickets"`
	MaxRunners         *int    `json:"max_runners"`
	RepairLimit        *int    `json:"repair_limit"`
	ConventionalTitles bool    `json:"conventional_mr_titles"`
	ReadyLabel         string  `json:"ready_label"`
}

func (c Config) Project(raw []byte, defaultBranch, readyLabel string) (Policy, bool, error) {
	var o ProjectSettings
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&o); e != nil {
		return Policy{}, false, e
	}
	if d.Decode(new(any)) != io.EOF || (o.Version != 1 && o.Version != 2) || o.Enabled == nil {
		return Policy{}, false, errors.New("enrollment requires version 1 or 2 and enabled")
	}
	if !*o.Enabled {
		return Policy{}, false, nil
	}
	if o.ReadyLabel != "" && o.ReadyLabel != readyLabel {
		return Policy{}, false, fmt.Errorf("ready_label must match %s", readyLabel)
	}
	p := c.Policy
	p.Roles = maps.Clone(p.Roles)
	c.Skills = maps.Clone(c.Skills)
	if c.Skills == nil {
		c.Skills = make(map[string]Skill)
	}
	p.ProjectSkills = make(map[string]string)
	for name, def := range o.Skills {
		if o.Version < 2 || !SingleName(name) || !validPath(def.Path) || !strings.HasSuffix(def.Path, "/SKILL.md") {
			return Policy{}, false, fmt.Errorf("invalid project skill %q", name)
		}
		if _, exists := c.Skills[name]; exists {
			return Policy{}, false, fmt.Errorf("project skill %q shadows a server skill", name)
		}
		c.Skills[name] = Skill{Path: def.Path}
		p.ProjectSkills[name] = def.Path
	}
	if o.Workflow != nil {
		p.Workflow = o.Workflow
		p.ManualOnly = o.Version == 2 && len(o.Workflow) == 0 && len(o.WorkerTasks) > 0
	}
	if o.Verify != nil {
		p.Verify = *o.Verify
	}
	if o.Target != nil {
		p.Target = *o.Target
	}
	if p.Target == "" {
		p.Target = defaultBranch
	}
	if o.RepairLimit != nil {
		p.RepairLimit = o.RepairLimit
	}
	if o.Planner != nil {
		p.Planner = *o.Planner
	}
	if o.Lead != nil {
		p.Lead = *o.Lead
	}
	if o.MaxTickets != nil {
		p.MaxTickets = *o.MaxTickets
	}
	if o.MaxRunners != nil {
		p.MaxRunners = *o.MaxRunners
	}
	for name, override := range o.Roles {
		r := p.Roles[name]
		if override.Effort != nil {
			r.Effort = *override.Effort
		}
		if override.Agent != nil {
			r.Agent = *override.Agent
		}
		if override.Kind != nil {
			r.Kind = *override.Kind
		}
		if override.Model != nil {
			r.Model = *override.Model
		}
		if override.SkillsByTask != nil {
			if o.Version < 2 {
				return Policy{}, false, errors.New("skills_by_task requires version 2")
			}
			r.SkillsByTask = maps.Clone(r.SkillsByTask)
			if r.SkillsByTask == nil {
				r.SkillsByTask = make(map[string][]string)
			}
			maps.Copy(r.SkillsByTask, override.SkillsByTask)
		}
		if override.Skills != nil {
			r.Skills = override.Skills
		}
		p.Roles[name] = r
	}
	p.WorkerFlows = make(map[string][]string)
	for name, override := range o.WorkerTasks {
		if _, ok := c.WorkerTasks[name]; !ok || o.Version < 2 || len(override.Workflow) == 0 {
			return Policy{}, false, fmt.Errorf("invalid project worker task %q", name)
		}
		p.WorkerFlows[name] = override.Workflow
	}
	for name, t := range c.WorkerTasks {
		flow := t.Workflow
		if override, ok := p.WorkerFlows[name]; ok {
			flow = override
		}
		for _, role := range flow {
			if p.Roles[role].Kind != "worker" {
				return Policy{}, false, fmt.Errorf("task %q requires worker role %q", name, role)
			}
		}
	}
	return p, true, c.Check(p, true)
}
