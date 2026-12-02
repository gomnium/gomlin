// Package providers routes project operations to the account that enrolled them.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/issues/providers/github"
	"github.com/gomnium/gomlin/internal/issues/providers/gitlab"
)

// A project key fits in an exact JSON number across the CLI and web clients.
const stride int64 = 1 << 40
const maxInstances = 8192

type connection struct {
	name    string
	slot    int
	connect func() (issues.Provider, error)
}
type route struct {
	forge  issues.Provider
	native int64
}
type Router struct {
	connections []connection
	mu          sync.RWMutex
	routes      map[int64]route
}

// Slot zero preserves pre-existing GitLab project IDs. Other slots belong
// to forge instances, independent of token rotation, account name or order.
func instanceSlots(dir string, all map[string]config.Account) (map[string]int, error) {
	path := filepath.Join(dir, "forge-instances.json")
	slots := []string{""}
	raw, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(raw, &slots); err != nil || len(slots) == 0 || len(slots) > maxInstances {
			return nil, errors.New("invalid forge instance registry")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	original := slices.Clone(slots)
	index := map[string]int{}
	for i, key := range slots {
		if key == "" && i == 0 {
			continue
		}
		if _, ok := index[key]; key == "" || ok {
			return nil, errors.New("invalid duplicate or empty forge instance")
		}
		index[key] = i
	}
	byName := map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		a := all[name]
		key := a.Provider + " " + a.URL
		slot, exists := index[key]
		if name == "" && (exists && slot != 0 || slots[0] != "" && slots[0] != key) {
			return nil, errors.New("legacy gitlab instance differs from the saved project namespace")
		}
		if !exists {
			if name == "" {
				slot = 0
				slots[0] = key
			} else {
				if len(slots) == maxInstances {
					return nil, errors.New("forge instance registry is full")
				}
				slot = len(slots)
				slots = append(slots, key)
			}
			index[key] = slot
		}
		byName[name] = slot
	}
	if !slices.Equal(original, slots) {
		data, err := json.Marshal(slots)
		if err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(dir, ".forge-instances-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		_, writeErr := tmp.Write(data)
		if err = errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
			return nil, err
		}
		if err = os.Rename(tmp.Name(), path); err != nil {
			return nil, err
		}
	}
	return byName, nil
}

func New(c config.Config) (issues.Provider, error) {
	// Preserve the single-account server's startup and historical lookups.
	if len(c.Accounts) == 0 {
		_, err := os.Stat(filepath.Join(c.StateDir, "forge-instances.json"))
		if errors.Is(err, os.ErrNotExist) {
			return gitlab.NewProvider(c)
		}
		if err != nil {
			return nil, err
		}
	}
	accounts := c.Connections()
	slots, err := instanceSlots(c.StateDir, accounts)
	if err != nil {
		return nil, err
	}
	r := &Router{}
	for _, name := range slices.Sorted(maps.Keys(accounts)) {
		a := accounts[name]
		connect := func() (issues.Provider, error) {
			switch a.Provider {
			case "gitlab":
				cfg := c
				cfg.GitLab = config.GitLabConnection{URL: a.URL, Group: a.Group, TokenFile: a.TokenFile}
				return gitlab.NewProvider(cfg)
			case "github":
				return github.New(a), nil
			default:
				return nil, fmt.Errorf("unknown provider %q", a.Provider)
			}
		}
		r.connections = append(r.connections, connection{name, slots[name], connect})
	}
	return r, nil
}
func (c connection) authenticated(ctx context.Context) (issues.Provider, error) {
	p, err := c.connect()
	if err == nil {
		err = p.Check(ctx)
	}
	return p, err
}

func (r *Router) Check(ctx context.Context) error {
	var problems []error
	for _, c := range r.connections {
		if _, err := c.authenticated(ctx); err != nil {
			problems = append(problems, fmt.Errorf("account %q: %w", c.name, err))
		} else {
			return nil
		}
	}
	return errors.Join(problems...)
}

func (r *Router) Projects(ctx context.Context, cfg config.Config) ([]issues.Project, error) {
	routes := map[int64]route{}
	var all []issues.Project
	var problems []error
	for _, c := range r.connections {
		forge, err := c.authenticated(ctx)
		var pp []issues.Project
		if err == nil {
			pp, err = forge.Projects(ctx, cfg)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("account %q: %w", c.name, err))
			continue
		}
		for _, p := range pp {
			if p.ID <= 0 || p.ID >= stride {
				return nil, fmt.Errorf("unsupported native project ID %d", p.ID)
			}
			id := int64(c.slot)*stride + p.ID
			if _, exists := routes[id]; exists {
				return nil, fmt.Errorf("multiple accounts enrolled project %s", p.Name)
			}
			routes[id] = route{forge, p.ID}
			p.ID, p.Account = id, c.name
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b issues.Project) int {
		if a.Account != b.Account {
			return strings.Compare(a.Account, b.Account)
		}
		return strings.Compare(a.Name, b.Name)
	})
	r.mu.Lock()
	r.routes = routes
	r.mu.Unlock()
	if err := errors.Join(problems...); err != nil {
		if len(problems) == len(r.connections) {
			return nil, err
		}
		return all, &issues.PartialDiscovery{Cause: err}
	}
	return all, nil
}
func (r *Router) lookup(pid int64) (route, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	x, ok := r.routes[pid]
	if !ok {
		return route{}, errors.New("project is not enrolled in a configured account")
	}
	return x, nil
}
