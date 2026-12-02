package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
)

func TestPlannerSelectsDistinctSkillsAndPreservesConversationForDraft(t *testing.T) {
	cfg, f := repairFixture(t, []string{"dev", "ci"}, 1)
	cfg.Policy.Planner = "john"
	cfg.Policy.Roles["john"] = config.Role{Kind: "planner", Agent: "test", SkillsByTask: map[string][]string{config.Clarify: {"interview"}, config.Draft: {"write"}}}
	cfg.Skills = map[string]config.Skill{}
	for name, text := range map[string]string{"interview": "INTERVIEW-INSTRUCTIONS", "write": "DRAFT-INSTRUCTIONS"} {
		path := filepath.Join(t.TempDir(), "SKILL.md")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		cfg.Skills[name] = config.Skill{Path: path}
	}
	f.project.Policy = cfg.Policy
	e, err := New(t.Context(), cfg, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := NewPlanner(e)
	defer p.Stop()
	v, err := p.Open(t.Context(), f.project.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := p.get(v.ID)
	session.wg.Wait()
	if err = p.Send(v.ID, "Classify invoices"); err != nil {
		t.Fatal(err)
	}
	session.wg.Wait()
	v, err = p.Get(v.ID)
	if err != nil || v.Preview != nil || len(v.Messages) != 2 || v.Messages[1].Text != "How are invoices tagged?" {
		t.Fatal(v, err)
	}
	if err = p.SendTask(v.ID, "Use existing tags", config.Draft); err != nil {
		t.Fatal(err)
	}
	session.wg.Wait()
	v, err = p.Get(v.ID)
	if err != nil || v.Error != "" || v.Preview == nil || v.Preview.Title != "Classify invoices" {
		t.Fatal(v, err)
	}
}
