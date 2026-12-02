package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/config"
)

type sourceRevision struct {
	commit string
	texts  map[string]string
}

// Catalog is owned by the server scan loop. Published maps are immutable.
type Catalog struct {
	sources map[config.SkillSource]sourceRevision
}

func (c *Catalog) Discover(ctx context.Context, cfg config.Config, legacy map[string]string) (map[string]string, error) {
	all := make(map[string]string, len(legacy))
	for name, text := range legacy {
		all[name] = text
	}
	next := map[config.SkillSource]sourceRevision{}
	for alias, src := range cfg.SkillSources {
		rev, ok := next[src]
		if !ok {
			var err error
			rev, err = refreshSource(ctx, cfg.StateDir, src, c.sources[src])
			if err != nil {
				return nil, fmt.Errorf("skill source %s: %w", alias, err)
			}
			next[src] = rev
		}
		for folder, text := range rev.texts {
			id := alias + "/" + folder
			if _, exists := all[id]; exists {
				return nil, fmt.Errorf("duplicate skill %q", id)
			}
			all[id] = text
		}
	}
	c.sources = next
	return all, nil
}

func refreshSource(ctx context.Context, state string, src config.SkillSource, old sourceRevision) (sourceRevision, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	key := sha256.Sum256([]byte(src.Repository + "\x00" + src.Ref))
	dir := filepath.Join(state, "skill-sources", fmt.Sprintf("%x", key))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return old, err
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s failed: %w", args[0], err)
		}
		return out, nil
	}
	if _, err := git("init", "--bare", "--quiet"); err != nil {
		return old, err
	}
	if _, err := git("fetch", "--quiet", "--depth=1", "--no-tags", "--", src.Repository, src.Ref); err != nil {
		return old, err
	}
	head, err := git("rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return old, err
	}
	commit := strings.TrimSpace(string(head))
	if old.commit == commit {
		return old, nil
	}
	tree, err := git("ls-tree", "-rlz", commit)
	if err != nil {
		return old, err
	}
	rev := sourceRevision{commit: commit, texts: map[string]string{}}
	total := 0
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasSuffix(path, "/SKILL.md") {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 4 || (fields[0] != "100644" && fields[0] != "100755") {
			continue
		}
		folder := strings.TrimSuffix(path, "/SKILL.md")
		if !fs.ValidPath(folder) || strings.ContainsAny(folder, "\\\r\n") {
			return old, fmt.Errorf("invalid skill folder %q", folder)
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil || size < 1 || size > 256<<10 {
			return old, fmt.Errorf("%s must contain 1–256 KiB of instructions", path)
		}
		total += size
		if total > 32<<20 {
			return old, fmt.Errorf("skill source exceeds 32 MiB of instructions")
		}
		raw, err := git("cat-file", "blob", fields[2])
		if err != nil {
			return old, err
		}
		if strings.TrimSpace(string(raw)) == "" {
			return old, fmt.Errorf("empty skill %s", path)
		}
		rev.texts[folder] = string(raw)
	}
	return rev, nil
}
