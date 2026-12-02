package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gomnium/gomlin/internal/acp"
	"github.com/gomnium/gomlin/internal/agent"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/ticketaccess"
)

// Re-evaluate server-owned access at session start, including for admitted
// tickets. Keep the snapshot's adapter identity, model and skills.
func (e *Engine) openTicketAgent(ctx context.Context, dir string, pid int64, role config.Role, profile config.Profile) (*agent.Session, func(), error) {
	access := e.Cfg.DeveloperAccess[role.Agent]
	if role.Kind != "developer" || !access.Network {
		a, err := agent.Open(ctx, dir, role, profile)
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	}
	trusted := e.Cfg.Profiles[role.Agent]
	if trusted.Provider != profile.Provider || !slices.Equal(trusted.Command, profile.Command) {
		return nil, nil, errors.New("admitted adapter differs from the current server developer profile")
	}
	var relay *ticketaccess.Relay
	var env []string
	if pid > 0 && (access.ReadIssues || len(access.GitMirrors) > 0) {
		project, err := e.Project(pid)
		if err != nil {
			return nil, nil, err
		}
		account := e.Cfg.Connections()[project.Account]
		access.GitMirrors = slices.DeleteFunc(slices.Clone(access.GitMirrors), func(m config.GitMirror) bool { return m.Account != project.Account })
		relay, err = ticketaccess.Start(ctx, access, filepath.Join(dir, ".git"), account.URL, account.TokenFile, pid, e.Forge)
		if err != nil {
			return nil, nil, err
		}
		env = relay.Env
	}
	launchDir, err := os.MkdirTemp(e.Cfg.StateDir, "gomlin-dev-")
	cleanup := func() {
		if relay != nil {
			relay.Close()
		}
		if launchDir != "" {
			_ = os.RemoveAll(launchDir)
		}
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	var modules []string
	for _, mirror := range access.GitMirrors {
		modules = append(modules, strings.TrimPrefix(mirror.Source, "https://"))
	}
	cache := filepath.Join(e.Cfg.StateDir, "build-cache", strconv.FormatInt(pid, 10))
	secrets := []string{e.Cfg.APITokenFile}
	for _, a := range e.Cfg.Connections() {
		secrets = append(secrets, a.TokenFile)
	}
	permission, processEnv, err := acp.CodexNetwork(ctx, launchDir, cache, profile.Command, modules, secrets)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	a, err := agent.OpenWithAccess(ctx, dir, role, profile, permission, append(env, processEnv...))
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return a, func() {
		a.Close()
		cleanup()
	}, nil
}
