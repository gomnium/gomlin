package gitlab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
)

func TestProjectSkillsUseEnrollmentCommitAndStayInTheirProject(t *testing.T) {
	cfg, err := config.Load("../../../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	first, second := strings.Repeat("c", 40), strings.Repeat("d", 40)
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/api/v4/projects" {
			fmt.Fprint(w, `[{"id":8,"path_with_namespace":"gomnium/one","default_branch":"main"},{"id":9,"path_with_namespace":"gomnium/two","default_branch":"main"}]`)
			return
		}
		ref := first
		if strings.HasPrefix(path, "/api/v4/projects/9/") {
			ref = second
		}
		_, file, _ := strings.Cut(path, "/repository/files/")
		value := "instructions for " + ref
		switch file {
		case ".gomlin.json":
			value = `{"enabled":true,"version":2,"verify_command":"check","role_overrides":{"developer":{"skills":["project/local"]}}}`
		case ".skills/local/SKILL.md":
			if got := r.URL.Query().Get("ref"); got != ref {
				t.Errorf("skill fetched at %q instead of enrollment commit", got)
			}
		default:
			t.Errorf("unexpected file %s", file)
		}
		data := repositoryFilePayload([]byte(value), file)
		data["commit_id"] = ref
		_ = json.NewEncoder(w).Encode(data)
	})
	p := Provider{client: c, cfg: cfg}
	pp, err := p.Projects(t.Context(), cfg)
	if err != nil || len(pp) != 2 || pp[0].Skills["project/local"] != "instructions for "+first || pp[1].Skills["project/local"] != "instructions for "+second {
		t.Fatal(pp, err)
	}
}
