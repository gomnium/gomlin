package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDashboardReferenceLinks(t *testing.T) {
	const issueURL = "https://forge.example/team/project/-/issues/80"
	const mrURL = "https://forge.example/team/project/-/merge_requests/94"
	const wideIssueURL = "https://forge.example/team/project/-/issues/123456789"
	const wideMRURL = "https://forge.example/team/project/-/merge_requests/987654321"
	link := func(target, label string) string {
		return ansi.SetHyperlink(target) + label + ansi.ResetHyperlink()
	}
	for _, tc := range []struct {
		name string
		tab  int
		job  string
		want string
	}{
		{"issue only", 0, `{"issue":80,"issue_url":"` + issueURL + `"}`, link(issueURL, "#80")},
		{"live with MR", 1, `{"issue":80,"issue_url":"` + issueURL + `","mr":94,"mr_url":"` + mrURL + `","live":{}}`, link(issueURL, "#80") + " · " + link(mrURL, "!94")},
		{"closed with missing issue URL", 2, `{"status":"closed","issue":80,"mr":94,"mr_url":"` + mrURL + `"}`, "#80 · " + link(mrURL, "!94")},
		{"invalid MR URL", 0, `{"issue":80,"issue_url":"` + issueURL + `","mr":94,"mr_url":"javascript:bad"}`, link(issueURL, "#80") + " · !94"},
		{"four-digit numbers", 0, `{"issue":1234,"issue_url":"https://forge.example/issues/1234","mr":1234,"mr_url":"https://forge.example/merge_requests/1234"}`, link("https://forge.example/issues/1234", "#1234") + " · " + link("https://forge.example/merge_requests/1234", "!1234")},
		{"wide numbers", 0, `{"issue":123456789,"issue_url":"` + wideIssueURL + `","mr":987654321,"mr_url":"` + wideMRURL + `"}`, link(wideIssueURL, "#123456789") + " · " + link(wideMRURL, "!987654321")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(t.Context(), nil, DefaultTheme())
			m.h, m.tab, m.page = 24, tc.tab, ""
			if err := json.Unmarshal([]byte(`{"jobs":[`+tc.job+`]}`), &m.status); err != nil {
				t.Fatal(err)
			}
			m.status.Jobs[0].ProjectName = "neighbor"
			for _, width := range []int{55, 96, 97, 100, 110} {
				m.w = width
				rendered := m.View().Content
				headerColumn, referenceColumn := -1, -1
				for _, line := range strings.Split(rendered, "\n") {
					plain := ansi.Strip(line)
					if i := strings.Index(plain, "Issue / MR"); i >= 0 {
						headerColumn = i
					}
					if strings.Contains(line, tc.want+" ") && strings.Contains(plain, "neighbor") &&
						strings.Count(line, "\x1b]8;") == strings.Count(tc.want, "\x1b]8;") {
						referenceColumn = ansi.StringWidth(strings.SplitN(plain, ansi.Strip(tc.want), 2)[0])
					}
				}
				if headerColumn < 0 || referenceColumn != headerColumn {
					t.Fatalf("width %d: want aligned reference spans %q: %q", width, tc.want, rendered)
				}
			}
		})
	}
}
