package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type logTail struct{ b []byte }

func (w *logTail) Write(p []byte) (int, error) {
	n := len(p)
	const limit = 12 << 10
	if len(p) >= limit {
		w.b = append(w.b[:0], p[n-limit:]...)
	} else {
		if excess := len(w.b) + n - limit; excess > 0 {
			w.b = w.b[excess:]
		}
		w.b = append(w.b, p...)
	}
	return n, nil
}

type gitAccess struct{ URL, File string }
type gitAccessKey struct{}

// Supply the group credential to Git only for the selected HTTPS repository.
func gitContext(ctx context.Context, raw, base, path string) context.Context {
	repo, err := url.Parse(raw)
	host, e := url.Parse(base)
	if err != nil || e != nil || repo.Scheme != "https" || repo.User != nil || repo.Host != host.Host || path == "" {
		return ctx
	}
	return context.WithValue(ctx, gitAccessKey{}, gitAccess{repo.String(), path})
}
func command(ctx context.Context, dir string, args ...string) (string, error) {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if g, ok := ctx.Value(gitAccessKey{}).(gitAccess); ok && len(args) > 1 && args[0] == "git" && (args[1] == "clone" || args[1] == "fetch" || args[1] == "push") {
		helper := `!f() { if test "$1" = get; then printf 'username=oauth2\npassword='; cat "$GOMLIN_GIT_TOKEN_FILE"; printf '\n'; fi; }; f`
		args = append([]string{"git", "-c", "credential.helper=", "-c", "credential.useHttpPath=true", "-c", "http.followRedirects=false", "-c", "credential." + g.URL + ".helper=" + helper}, args[1:]...)
		env = append(env, "GOMLIN_GIT_TOKEN_FILE="+g.File)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		e := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(e, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return e
	}
	cmd.WaitDelay = 2 * time.Second
	var log logTail
	cmd.Stdout = &log
	cmd.Stderr = &log
	e := cmd.Run()
	output := string(bytes.TrimSpace(log.b))
	if e != nil {
		return output, fmt.Errorf("%s: %w\n%s", args[0], e, output)
	}
	return output, nil
}
func checkout(ctx context.Context, dir, repo, target, branch string) error {
	if strings.HasPrefix(target, "-") || strings.HasPrefix(repo, "-") || target == "" || repo == "" {
		return errors.New("missing or invalid Git remote or branch")
	}
	if _, e := os.Stat(filepath.Join(dir, ".git")); e == nil {
		name, e := command(ctx, dir, "git", "symbolic-ref", "--short", "HEAD")
		if e != nil {
			return e
		}
		if name != branch {
			return errors.New("saved checkout is on another branch")
		}
		return nil
	}
	if e := os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
		return e
	}
	tmp, e := os.MkdirTemp(filepath.Dir(dir), ".clone-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if _, e = command(ctx, tmp, "git", "clone", "--quiet", "--branch", target, "--", repo, "."); e != nil {
		return e
	}
	if branch != target {
		if _, e = command(ctx, tmp, "git", "switch", "-c", branch); e != nil {
			return e
		}
	}
	return os.Rename(tmp, dir)
}
func prepareCommit(ctx context.Context, dir, branch string, id int) (string, error) {
	name, e := command(ctx, dir, "git", "symbolic-ref", "--short", "HEAD")
	if e != nil || name != branch {
		return "", errors.New("worker changed the checkout branch")
	}
	if _, e = command(ctx, dir, "git", "add", "-A"); e != nil {
		return "", e
	}
	changed, e := command(ctx, dir, "git", "diff", "--cached", "--name-only")
	if e != nil {
		return "", e
	}
	if changed != "" {
		if _, e = command(ctx, dir, "git", "commit", "-m", fmt.Sprintf("feat: implement issue #%d", id)); e != nil {
			return "", e
		}
	}
	return command(ctx, dir, "git", "rev-parse", "HEAD")
}
