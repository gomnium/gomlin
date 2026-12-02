package engine

import (
	"fmt"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"maps"
	"slices"
)

func selectedSkills(policy config.Policy, global, local map[string]string) map[string]string {
	out := map[string]string{}
	for name := range policy.SkillNames() {
		if text, ok := local[name]; ok {
			out[name] = text
		} else if text, ok := global[name]; ok {
			out[name] = text
		}
	}
	return out
}
func validateCatalog(base config.Policy, projects []issues.Project, global map[string]string) error {
	for _, p := range append(slices.Clone(projects), issues.Project{Name: "server policy", Policy: base}) {
		for n := range p.Policy.SkillNames() {
			if global[n] == "" && p.Skills[n] == "" {
				return fmt.Errorf("%s references missing skill %q", p.Name, n)
			}
		}
	}
	return nil
}
func (e *Engine) SkillNames() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Sorted(maps.Keys(e.skills))
}
