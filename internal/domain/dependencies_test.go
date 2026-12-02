package domain

import "testing"

func TestIssuePlanDeclaration(t *testing.T) {
	block := func(s string) string { return "```yaml\n" + s + "\n```" }
	one := block("gomlin:\n  execution: executable")
	for _, bad := range []string{
		one + "\n" + one,
		one[:len(one)-3],
		block("gomlin: {execution: tracking, typo: true}"),
		block("gomlin: {execution: maybe}"),
		block("gomlin: {execution: executable, depends_on: [{issue: '#0', required_state: closed}]}"),
		block("gomlin: {execution: executable, depends_on: [{issue: '#4'}]}"),
	} {
		if _, err := ReadIssuePlan(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, plain := range []string{"Related to #4", block("other: value"), "````markdown\n" + one + "\n````"} {
		if got, err := ReadIssuePlan(plain); got != nil || err != nil {
			t.Errorf("plain: %v %v", got, err)
		}
	}
	if got, err := ReadIssuePlan(one); err != nil || got == nil || got.Execution != "executable" {
		t.Fatalf("valid: %v %v", got, err)
	}
}
