package planner

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDraftTitle(t *testing.T) {
	for _, tc := range []struct{ existing, session, proposal, request, want string }{
		{"Named by operator", "Generated", "", "request", "Named by operator"},
		{"You", "New splash screen", "", "You\nAdd a mascot\n\nPlanner\nQuestions", "New splash screen"},
		{"", "", "New mascot", "Add a logo", "New mascot"},
		{"You", "", "", "You\nAdd a new splashscreen with a female version as logo\n\nPlanner\nQuestions", "Add a new splashscreen with a female version as logo"},
		{"", "", "", "Planner\nQuestion?", "Untitled draft"},
		{"", "", "", "You can restart the client", "You can restart the client"},
	} {
		if got := DraftTitle(tc.existing, tc.session, tc.proposal, tc.request); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	got := DraftTitle("", "", "", strings.Repeat("🌱", 125))
	if !utf8.ValidString(got) || len(got) != 252 {
		t.Fatal(got)
	}
}
