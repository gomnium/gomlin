package config

import (
	"slices"
	"testing"
)

func TestProjectTaskOverridesAndLocalRegistry(t *testing.T) {
	c, err := Load("../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	r := c.Policy.Roles["planner"]
	r.SkillsByTask = map[string][]string{Clarify: {"grill-me"}, Repair: {"to-tickets"}}
	c.Policy.Roles["planner"] = r
	c.SkillSources = map[string]SkillSource{"shared": {Repository: "skills", Ref: "main"}}
	p, _, err := c.Project([]byte(`{"version":2,"enabled":true,"verify_command":"check","skills":{"local":{"path":".skills/local/SKILL.md"}},"role_overrides":{"planner":{"skills_by_task":{"clarify_ticket":[],"draft_tickets":["shared/development/smoke-test","local"]}}}}`), "main", "ai-ready")
	if err != nil {
		t.Fatal(err)
	}
	got := p.Roles["planner"]
	if len(got.ForTask(Clarify).Skills) != 0 || !slices.Equal(got.ForTask(Draft).Skills, []string{"shared/development/smoke-test", "local"}) || got.ForTask(Repair).Skills[0] != "to-tickets" || !slices.Equal(got.ForTask("").Skills, r.Skills) || len(c.Policy.Roles["planner"].ForTask(Clarify).Skills) != 1 {
		t.Fatal(got)
	}
	for _, bad := range []string{`{"skills":{"bad":{"path":"../SKILL.md"}}}`, `{"skills":{"implement":{"path":".skills/a/SKILL.md"}}}`, `{"role_overrides":{"planner":{"skills_by_task":{"typo":[]}}}}`} {
		raw := `{"version":2,"enabled":true,"verify_command":"verify",` + bad[1:]
		if _, _, err := c.Project([]byte(raw), "main", "ai-ready"); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestManualOnlyProjectSelectsOwnTeamWithoutVerification(t *testing.T) {
	cfg, err := Load("../../examples/server.vm-ai.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"version":2,"enabled":true,"workflow":[],"worker_tasks":{"tag_documents":{"workflow":["records"]}},"role_overrides":{"records":{"kind":"worker","agent":"codex","skills_by_task":{"tag_documents":["project/legal-filing"]}}}}`)
	p, enabled, err := cfg.Project(raw, "main", "ai-ready")
	if err != nil || !enabled || !p.ManualOnly || p.Verify != "" || !slices.Equal(p.WorkerFlows["tag_documents"], []string{"records"}) || !slices.Equal(cfg.WorkerTasks["tag_documents"].Workflow, []string{"archivist"}) {
		t.Fatal(p, err)
	}
}
