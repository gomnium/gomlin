package recovery

import (
	"github.com/gomnium/gomlin/internal/config"
	"testing"
)

func TestLeadRoutesOnlyToAConfiguredAgentInTheWorkflow(t *testing.T) {
	p := config.Policy{Workflow: []string{"build", "review", "ci"}}
	for _, tc := range []struct {
		input string
		want  int
	}{
		{`{"role":"review","reason":"inspect failure"}`, 1}, {`{"role":"build","reason":"repair"}`, 0},
		{`{"role":"ci","reason":"retry"}`, -1}, {`{"role":"absent","reason":"retry"}`, -1},
		{`{"role":"build","reason":""}`, -1}, {`not JSON`, -1},
	} {
		i, err := Destination(p, tc.input)
		if tc.want < 0 && err == nil || tc.want >= 0 && (err != nil || i != tc.want) {
			t.Errorf("%s: %d %v", tc.input, i, err)
		}
	}
}
