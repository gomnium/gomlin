package ticketaccess

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type reader struct{ t *testing.T }

func (r reader) Ticket(_ context.Context, project, iid int64) (issues.Ticket, error) {
	if project != 45 || iid != 74 {
		r.t.Errorf("unexpected issue %d/%d", project, iid)
	}
	return issues.Ticket{ID: iid, Title: "Live issue"}, nil
}

func TestDeveloperReadsLiveIssueAndDownloadsPrivateModule(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	module := "github.com/test-gomlin-fixtures/private"
	git("init", "-q", "source")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("source/go.mod", "module "+module+"\n\ngo 1.23\n")
	write("source/lib.go", "package lib\n")
	git("-C", "source", "add", ".")
	git("-C", "source", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
	git("-C", "source", "tag", "v0.1.0")
	git("clone", "--bare", "source", "group/private.git")
	backend := cgi.Handler{Path: filepath.Join(git("--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		user, password, ok := req.BasicAuth()
		if !ok || user != "oauth2" || password != "fixture-private-token" {
			http.Error(w, "unauthenticated", 401)
			return
		}
		backend.ServeHTTP(w, req)
	}))
	defer upstream.Close()
	write("token", "fixture-private-token\n")
	cfg := config.DeveloperAccess{ReadIssues: true, GitMirrors: []config.GitMirror{{Source: "https://" + module, Project: "group/private"}}}
	r, err := Start(ctx, cfg, root, upstream.URL, filepath.Join(root, "token"), 45, reader{t})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	var address string
	for _, entry := range r.Env {
		key, value, _ := strings.Cut(entry, "=")
		if strings.Contains(value, "fixture-private-token") || strings.Contains(value, filepath.Join(root, "token")) {
			t.Fatal("server credential reached developer environment")
		}
		t.Setenv(key, value)
		if key == "GOMLIN_ISSUES_URL" {
			address = value
		}
	}
	resp, err := http.Get(address + "/74")
	if err != nil {
		t.Fatal(err)
	}
	var issue issues.Ticket
	err = json.NewDecoder(resp.Body).Decode(&issue)
	resp.Body.Close()
	if err != nil || issue.Title != "Live issue" {
		t.Fatalf("issue read: %+v %v", issue, err)
	}
	base := strings.TrimSuffix(address, "/issues")
	for _, p := range []string{"/git/0/info/refs?service=git-receive-pack", "/git/0/git-receive-pack", "/git/1/info/refs?service=git-upload-pack", "/issues/74/notes"} {
		resp, err := http.Get(base + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("accepted %s", p)
		}
	}
	t.Setenv("GOENV", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOPRIVATE", module)
	t.Setenv("GONOPROXY", module)
	t.Setenv("GONOSUMDB", module)
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	write("go.mod", "module fixture\n\ngo 1.23\n")
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", module+"@v0.1.0")
	cmd.Dir = root
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("download through read-only Git: %s %v", result, err)
	}
	var downloaded struct{ Dir string }
	if err := json.Unmarshal(result, &downloaded); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(downloaded.Dir, "lib.go"))
	if err != nil || string(content) != "package lib\n" {
		t.Fatalf("wrong module: %s %v", content, err)
	}
	r.Close()
	if resp, err := http.Get(address + "/74"); err == nil {
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		t.Fatal("turn access remained available")
	}
}
