package config

import (
	"slices"
	"testing"
)

func TestExampleAndProjectOverrides(t *testing.T) {
	cfg, err := Load("../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"version":1,"enabled":true,"verify_command":"go test ./...","workflow":["developer","ci"],"role_overrides":{"developer":{"model":"local-14b","skills":[]}}}`)
	p, on, err := cfg.Project(raw, "trunk", "ai-ready")
	if err != nil || !on {
		t.Fatal(err)
	}
	if !slices.Equal(p.Workflow, []string{"developer", "ci"}) || len(p.Roles["developer"].Skills) != 0 || p.Roles["developer"].Model != "local-14b" || len(cfg.Policy.Workflow) != 3 || len(cfg.Policy.Roles["developer"].Skills) != 1 || p.Target != "trunk" {
		t.Fatalf("inheritance: %+v", p)
	}
	if _, _, err = cfg.Project([]byte(`{"version":1,"enabled":true}`), "main", "ai-ready"); err == nil {
		t.Fatal("missing verification command accepted")
	}
}

func TestProjectOverridesFailFastAndLeaveOtherProjectsAlone(t *testing.T) {
	cfg, err := Load("../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{
		`{"version":1,"enabled":true,"typo":1}`, `{"version":3,"enabled":true}`, `{"version":1,"enabled":true}{}`,
		`{"version":1,"enabled":true,"ready_label":"start"}`, `{"version":1,"enabled":true,"workflow":[]}`,
		`{"version":1,"enabled":true,"workflow":["typo"]}`, `{"version":1,"enabled":true,"lead":"missing"}`,
		`{"version":1,"enabled":true,"role_overrides":{"developer":{"skills":["unknown"]}}}`,
		`{"version":1,"enabled":true,"role_overrides":{"developer":{"agent":"unknown"}}}`,
	} {
		cfg.Policy.Verify = "make verify"
		if _, _, err := cfg.Project([]byte(tc), "trunk", "ai-ready"); err == nil {
			t.Errorf("accepted %s", tc)
		}
	}
	cfg.Policy.Verify = ""
	if _, on, err := cfg.Project([]byte(`{"version":1,"enabled":false}`), "main", "ai-ready"); err != nil || on {
		t.Fatalf("disabled: %v %v", on, err)
	}
	raw := []byte(`{"version":1,"enabled":true,"verify_command":"check","target_branch":"stable","planner":"plan2","lead":"reviewer","max_tickets":3,"max_runners":2,"repair_limit":0,"role_overrides":{"plan2":{"kind":"planner","agent":"codex","model":"other","reasoning_effort":"high","skills":["grill-me"]}}}`)
	p, on, err := cfg.Project(raw, "trunk", "ai-ready")
	if err != nil || !on || p.Target != "stable" || p.Verify != "check" || p.MaxTickets != 3 || p.MaxRunners != 2 || *p.RepairLimit != 0 || p.Planner != "plan2" || p.Lead != "reviewer" || p.Roles["plan2"].Effort != "high" {
		t.Fatalf("wrong effective policy: %+v, %v", p, err)
	}
	if _, exists := cfg.Policy.Roles["plan2"]; exists || cfg.Policy.Target != "" || cfg.Policy.Verify != "" || *cfg.Policy.RepairLimit == 0 {
		t.Fatal("per-project override leaked into central config")
	}
}
