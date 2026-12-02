package agent

import (
	"context"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/config"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func ReadSkills(ctx context.Context, c config.Config) (map[string]string, error) {
	values := make(map[string]string, len(c.Skills))
	for name, src := range c.Skills {
		content, e := readSkill(ctx, src)
		if e != nil {
			return nil, fmt.Errorf("skill %s: %w", name, e)
		}
		values[name] = content
	}
	return values, nil
}
func readSkill(ctx context.Context, s config.Skill) (string, error) {
	path := s.Path
	if s.Repository != "" {
		if strings.HasPrefix(s.Repository, "-") || strings.HasPrefix(s.Ref, "-") {
			return "", errors.New("invalid Git repository or ref")
		}
		tmp, e := os.MkdirTemp("", "gomlin-skill-*")
		if e != nil {
			return "", e
		}
		defer os.RemoveAll(tmp)
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		for _, args := range [][]string{{"init", "-q"}, {"fetch", "--depth=1", "--", s.Repository, s.Ref}, {"checkout", "--detach", "FETCH_HEAD"}} {
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir = tmp
			if e = cmd.Run(); e != nil {
				return "", fmt.Errorf("Git %s failed: %w", args[0], e)
			}
		}
		path = filepath.Join(tmp, s.Path)
		if fi, x := os.Stat(path); x == nil && fi.IsDir() {
			path = filepath.Join(path, "SKILL.md")
		}
		resolved, e := filepath.EvalSymlinks(path)
		if e != nil {
			return "", e
		}
		base, e := filepath.EvalSymlinks(tmp)
		if e != nil {
			return "", e
		}
		rel, e := filepath.Rel(base, resolved)
		if e != nil || !filepath.IsLocal(rel) {
			return "", errors.New("skill escapes repository")
		}
		path = resolved
	}
	if s.Repository == "" {
		if fi, x := os.Stat(path); x == nil && fi.IsDir() {
			path = filepath.Join(path, "SKILL.md")
		}
	}
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 256<<10+1))
	if e != nil {
		return "", e
	}
	if len(b) > 256<<10 || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("skill must contain 1–256 KiB of instructions")
	}
	return string(b), nil
}
func Instructions(r config.Role, skills map[string]string) string {
	var b strings.Builder
	for _, n := range r.Skills {
		fmt.Fprintf(&b, "\nSkill %s\n%s\n", n, skills[n])
	}
	return b.String()
}
