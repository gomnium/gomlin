//go:build unix

package planner

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/gomnium/gomlin/internal/domain"
	"github.com/gomnium/gomlin/internal/state"
)

var ErrCreateRejected = errors.New("tracker rejected issue creation")

// Tracker is bound to one enrolled project and one authorized issue author.
type Tracker interface {
	Find(context.Context, string) (Ref, bool, error)
	Create(context.Context, Ticket) (Ref, error)
	LinkChildren(context.Context, Ref, []Ref) error
	Queue(context.Context, Ref, Ticket) error
}

type Ref struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

type Publication struct {
	Draft    int64           `json:"draft,omitempty"`
	ID       string          `json:"id"`
	Scope    string          `json:"scope"`
	Plan     Plan            `json:"plan"`
	Author   string          `json:"author,omitempty"`
	Created  map[string]Ref  `json:"created"`
	InFlight string          `json:"in_flight,omitempty"`
	Queued   map[string]bool `json:"queued"`
}

func NewPublication(scope string, p Plan) *Publication {
	return &Publication{ID: rand.Text(), Scope: scope, Plan: p, Created: map[string]Ref{}, Queued: map[string]bool{}}
}

func Pending(dir string) (*Publication, error) {
	data, err := os.ReadFile(filepath.Join(dir, "pending.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Publication
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if !filepath.IsLocal(p.ID) || p.ID == "." || filepath.Base(p.ID) != p.ID || p.Created == nil || p.Queued == nil {
		return nil, errors.New("incomplete publication journal")
	}
	return &p, nil
}

// Publish durably records the approved graph before writing issues. Dependencies
// are created first so every scheduling reference uses an actual tracker ID.
func Publish(ctx context.Context, dir, author string, approved *Publication, tracker Tracker) (Ref, error) {
	ordered, err := approved.Plan.Order()
	if err != nil {
		return Ref{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Ref{}, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "publish.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Ref{}, err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return Ref{}, errors.New("another dashboard is publishing tickets for this project")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "published-"+approved.ID+".json")); err == nil {
		var ref Ref
		if err = json.Unmarshal(data, &ref); err != nil {
			return Ref{}, err
		}
		if pending, err := Pending(dir); err != nil {
			return Ref{}, err
		} else if pending != nil && pending.ID == approved.ID {
			return ref, os.Remove(filepath.Join(dir, "pending.json"))
		}
		return ref, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Ref{}, err
	}
	p, err := Pending(dir)
	if err != nil {
		return Ref{}, err
	}
	if p != nil && (p.ID != approved.ID || p.Scope != approved.Scope || p.Author != author) {
		return Ref{}, errors.New("another approved publication is pending; reopen Create with its original project policy and author")
	}
	if p == nil {
		if err := approved.Plan.validateCriteria(); err != nil {
			return Ref{}, err
		}
		v := *approved
		v.Author = author
		p = &v
	}
	path := filepath.Join(dir, "pending.json")
	save := func() error { return state.WriteJSON(path, p) }
	if err := save(); err != nil {
		return Ref{}, err
	}
	expected := map[string]Ticket{}
	create := func(key string, t Ticket) (Ref, error) {
		marker := "<!-- gomlin-plan:" + p.ID + ":" + key + " -->"
		t.Body += "\n\n" + marker
		if ref, ok := p.Created[key]; ok {
			expected[ref.Key] = t
			return ref, nil
		}
		var ref Ref
		if p.InFlight == key {
			existing, ok, err := tracker.Find(ctx, marker)
			if err != nil {
				return ref, err
			}
			if !ok {
				return ref, fmt.Errorf("delivery of %s is unconfirmed; look for %s before retrying. No second create was sent", key, marker)
			}
			ref = existing
		} else {
			if p.InFlight != "" {
				return ref, errors.New("publication journal has an unresolved issue")
			}
			p.InFlight = key
			if err := save(); err != nil {
				return ref, err
			}
			ref, err = tracker.Create(ctx, t)
			if err != nil {
				if errors.Is(err, ErrCreateRejected) {
					p.InFlight = ""
					if e := save(); e != nil {
						return ref, e
					}
				}
				return ref, err
			}
		}
		expected[ref.Key] = t
		p.Created[key] = ref
		p.InFlight = ""
		return ref, save()
	}
	var children []Ref
	for _, t := range ordered {
		var deps []domain.Dependency
		for _, d := range t.DependsOn {
			if ref, ok := p.Created[d.Issue]; ok {
				d.Issue = ref.Key
			}
			deps = append(deps, d)
		}
		issue := t.Ticket
		issue.Body += "\n\n" + declaration("executable", deps)
		ref, err := create(t.Key, issue)
		if err != nil {
			return Ref{}, err
		}
		children = append(children, ref)
	}
	root := p.Plan.Ticket
	mode := "executable"
	if len(children) > 0 {
		mode = "tracking"
		var b strings.Builder
		b.WriteString("\n\n## Tasks\n")
		for _, t := range p.Plan.Tasks {
			fmt.Fprintf(&b, "\n- %s — %s", p.Created[t.Key].Key, t.Title)
		}
		root.Body += b.String()
	}
	root.Body += "\n\n" + declaration(mode, root.DependsOn)
	rootRef, err := create("root", root)
	if err != nil {
		return Ref{}, err
	}
	if len(children) == 0 {
		children = []Ref{rootRef}
	} else if err := tracker.LinkChildren(ctx, rootRef, children); err != nil {
		return Ref{}, err
	}
	for _, ref := range children {
		if p.Queued[ref.Key] {
			continue
		}
		if err := tracker.Queue(ctx, ref, expected[ref.Key]); err != nil {
			return Ref{}, err
		}
		p.Queued[ref.Key] = true
		if err := save(); err != nil {
			return Ref{}, err
		}
	}
	if err := state.WriteJSON(filepath.Join(dir, "published-"+p.ID+".json"), rootRef); err != nil {
		return Ref{}, err
	}
	return rootRef, os.Remove(path)
}
