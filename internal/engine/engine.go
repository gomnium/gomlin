package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/activity"
	"github.com/gomnium/gomlin/internal/agent"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/domain"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/pricing"
	"github.com/gomnium/gomlin/internal/protocol"
	"github.com/gomnium/gomnium/orm"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	Queued           = "queued"
	Running          = "running"
	publishing       = "publishing"
	publishingAuth   = "publishing login required"
	Waiting          = "needs input"
	Auth             = "login required"
	Blocked          = "blocked"
	Ready            = "ready to merge"
	Merged           = "merged"
	Closed           = "closed"
	IssueUnavailable = protocol.IssueUnavailable
	mrUnavailable    = "merge request unavailable"
	Tracking         = "tracking"
)

type Snapshot struct {
	Project       string
	Repo          string
	DefaultBranch string
	Policy        config.Policy
	Profiles      map[string]config.Profile
	Skills        map[string]string
	Ticket        issues.Ticket
}
type Job = protocol.Job
type Overview = protocol.Overview
type liveTurn struct {
	session *agent.Session
	role    string
	started time.Time
}

type Engine struct {
	prices          *pricing.Book
	catalog         agent.Catalog
	legacySkills    map[string]string
	manual          map[string]int64
	Cfg             config.Config
	Forge           issues.Provider
	Store           *model.Store
	ctx             context.Context
	wg              sync.WaitGroup
	mu              sync.RWMutex
	settings        config.Config
	projects        []issues.Project
	skills          map[string]string
	busy            map[int]int
	live            map[int]liveTurn
	lastError       string
	wake            chan struct{}
	turn            sync.Mutex
	integration     sync.Mutex
	pendingOutcomes map[int]providerOutcome // guarded by turn
	promoting       map[int]string          // verified head, guarded by turn
}

func New(ctx context.Context, c config.Config, p issues.Provider, s *model.Store) (*Engine, error) {
	if err := p.Check(ctx); err != nil {
		return nil, err
	}
	projects, err := p.Projects(ctx, c)
	var partial *issues.PartialDiscovery
	if err != nil && !errors.As(err, &partial) {
		return nil, err
	}
	legacy, err := agent.ReadSkills(ctx, c)
	if err != nil {
		return nil, err
	}
	var catalog agent.Catalog
	skills, err := catalog.Discover(ctx, c, legacy)
	if err != nil {
		return nil, err
	}
	if err = validateCatalog(c.Policy, projects, skills); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(c.StateDir, "probe-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	probes := map[string]bool{}
	check := func(role config.Role) error {
		key := role.Agent + "/" + role.Kind + "/" + role.Model + "/" + role.Effort
		if probes[key] {
			return nil
		}
		probes[key] = true
		probe := Engine{Cfg: c}
		_, closeSession, err := probe.openTicketAgent(ctx, dir, 0, role, c.Profiles[role.Agent])
		if err != nil {
			return fmt.Errorf("ACP %s (%s): %w", role.Agent, role.Model, err)
		}
		closeSession()
		return nil
	}
	used := map[string]bool{}
	for _, policy := range appendPolicies(c.Policy, projects) {
		for _, role := range policy.Roles {
			used[role.Agent] = true
			if err = check(role); err != nil {
				return nil, err
			}
		}
	}
	for name := range c.Profiles {
		if !used[name] {
			if err = check(config.Role{Kind: "reviewer", Agent: name}); err != nil {
				return nil, err
			}
		}
	}
	return &Engine{prices: pricing.OpenBook(c.StateDir), catalog: catalog, legacySkills: legacy, manual: map[string]int64{}, Cfg: c, settings: c, Forge: p, Store: s, ctx: ctx, projects: projects, skills: skills, busy: map[int]int{}, pendingOutcomes: map[int]providerOutcome{}, promoting: map[int]string{}, live: map[int]liveTurn{}, wake: make(chan struct{}, 1)}, nil
}
func appendPolicies(p config.Policy, projects []issues.Project) []config.Policy {
	out := []config.Policy{p}
	for _, x := range projects {
		out = append(out, x.Policy)
	}
	return out
}
func (e *Engine) Start() {
	if e.prices != nil {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.prices.Run(e.ctx, func(err error) { log.Printf("model price refresh: %v", err) })
		}()
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		timer := time.NewTicker(time.Duration(e.Cfg.PollSeconds) * time.Second)
		defer timer.Stop()
		for {
			err := e.cycle(e.ctx)
			e.mu.Lock()
			if err != nil {
				e.lastError = err.Error()
			} else {
				e.lastError = ""
			}
			e.mu.Unlock()
			select {
			case <-e.ctx.Done():
				return
			case <-e.wake:
			case <-timer.C:
			}
		}
	}()
}
func (e *Engine) Wait() { e.wg.Wait() }
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}
func (e *Engine) Projects() []issues.Project {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Clone(e.projects)
}
func (e *Engine) Project(id int64) (issues.Project, error) {
	for _, p := range e.Projects() {
		if id == p.ID {
			return p, nil
		}
	}
	return issues.Project{}, errors.New("project is not enrolled")
}
func (e *Engine) JobActivity(id int) activity.Snapshot {
	e.mu.RLock()
	turn, ok := e.live[id]
	e.mu.RUnlock()
	if !ok {
		return activity.Snapshot{}
	}
	out := turn.session.LiveOutput()
	if len(out.Agents) > 0 {
		out.Agents[0].Title = turn.role
	}
	return out
}

func (e *Engine) Workspace() string { return e.Cfg.StateDir }

func (e *Engine) Context() context.Context { return e.ctx }
func held(status string) bool {
	return status == Running || status == publishing || status == publishingAuth || status == Waiting || status == Auth
}
func (e *Engine) Overview(ctx context.Context) (Overview, error) {
	rows, err := e.Store.QueryRun().OrderBy(orm.Desc("ID")).All(ctx)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Jobs: []Job{}}
	e.mu.RLock()
	defer e.mu.RUnlock()
	out.Error = e.lastError
	out.Workers = len(e.live) + len(e.manual)
	out.ReservedRunners = len(e.manual)
	out.MaxTickets = e.settings.MaxTickets
	out.MaxRunners = e.settings.MaxRunners
	projects := make(map[int]issues.Project, len(e.projects))
	for _, project := range e.projects {
		projects[int(project.ID)] = project
	}
	for _, r := range rows {
		j := Job{ID: r.ID, Project: r.ProjectID, Issue: r.IssueID, Title: r.Title, Status: r.Status, Rounds: r.Rounds, Detail: r.Detail, MR: r.MergeRequest, MRURL: r.MergeRequestURL}
		if j.MRURL == "" && j.MR > 0 && (j.Status == Ready || j.Status == Merged) {
			j.MRURL = j.Detail
		}
		switch r.Status {
		case publishing:
			j.Status = Running
		case publishingAuth:
			j.Status = Auth
		}
		var snap Snapshot
		_ = json.Unmarshal([]byte(r.Policy), &snap)
		j.ProjectName, j.RepairLimit = snap.Project, snap.Policy.RepairLimit
		j.CanRetryReview = r.Status == Blocked && retryableReview(&r, snap)
		project, enrolled := projects[r.ProjectID]
		if j.ProjectName == "" && enrolled {
			j.ProjectName, j.RepairLimit = project.DisplayName(), project.Policy.RepairLimit
		}
		j.IssueURL = issues.ReferenceURL(project.IssueURLPrefix, j.Issue)
		if j.IssueURL == "" && snap.Ticket.ID == int64(j.Issue) {
			j.IssueURL = snap.Ticket.URL
		}
		if j.MRURL == "" {
			j.MRURL = issues.ReferenceURL(project.MRURLPrefix, j.MR)
		}
		if r.Position >= 0 && r.Position < len(snap.Policy.Workflow) {
			j.Stage = snap.Policy.Workflow[r.Position]
		}
		if r.Usage != "" {
			if err := json.Unmarshal([]byte(r.Usage), &j.Sessions); err != nil {
				return out, err
			}
		}
		for i := range j.Sessions {
			entry := &j.Sessions[i]
			profile := snap.Profiles[entry.Agent]
			e.prices.Estimate(entry, profile.Provider, profile.Rates)
		}
		if len(j.Sessions) > 0 {
			j.Usage = j.Sessions[len(j.Sessions)-1].Usage
		}
		j.Cost = pricing.Sum(j.Sessions)
		if turn, ok := e.live[r.ID]; ok {
			activity, usage := turn.session.Status()
			role := snap.Policy.Roles[turn.role]
			profile := snap.Profiles[role.Agent]
			entry := pricing.Entry{Model: role.Model, Usage: usage, StartedAt: turn.started.Unix()}
			e.prices.Estimate(&entry, profile.Provider, profile.Rates)
			j.Usage = entry.Usage
			j.Usage.EstimatedCost = entry.Estimated
			j.Live = &protocol.LiveTurn{Role: turn.role, Activity: activity.Detail, StartedAt: turn.started.Unix()}
			if !activity.LastUpdate.IsZero() {
				j.Live.LastUpdate = activity.LastUpdate.Unix()
			}
		}
		if held(r.Status) {
			out.Active++
			out.ReservedRunners++
		}
		out.Jobs = append(out.Jobs, j)
	}
	return out, nil
}
func (e *Engine) refreshCatalog(ctx context.Context, c config.Config, pp []issues.Project) (map[string]string, error) {
	legacy := e.legacySkills
	if !maps.Equal(c.Skills, e.settings.Skills) {
		var err error
		legacy, err = agent.ReadSkills(ctx, c)
		if err != nil {
			return nil, err
		}
	}
	skills, err := e.catalog.Discover(ctx, c, legacy)
	if err != nil {
		return nil, err
	}
	if err = validateCatalog(c.Policy, pp, skills); err != nil {
		return nil, err
	}
	e.legacySkills = legacy
	return skills, nil
}
func (e *Engine) cycle(ctx context.Context) error {
	e.turn.Lock()
	defer e.turn.Unlock()
	rows, err := e.Store.QueryRun().OrderBy(orm.Asc("ID")).All(ctx)
	if err != nil {
		return err
	}
	tickets, skip, syncErr := e.reconcile(ctx, rows)
	problems := []error{syncErr}
	c := e.Cfg
	if c.Source != "" {
		loaded, err := config.Load(c.Source)
		if err != nil {
			return errors.Join(syncErr, err)
		}
		if loaded.Listen != c.Listen || loaded.StateDir != c.StateDir || loaded.GitLab != c.GitLab || !maps.Equal(loaded.Accounts, c.Accounts) || loaded.APITokenFile != c.APITokenFile || loaded.PollSeconds != c.PollSeconds {
			return errors.Join(syncErr, errors.New("restart the server to apply connection, storage or polling changes"))
		}
		c = loaded
	}
	pp, err := e.Forge.Projects(ctx, c)
	var partial *issues.PartialDiscovery
	if errors.As(err, &partial) {
		problems = append(problems, err)
	} else if err != nil {
		return errors.Join(syncErr, err)
	}
	skills, refreshErr := e.refreshCatalog(ctx, c, pp)
	if refreshErr != nil {
		problems = append(problems, refreshErr)
		// Existing runs have immutable snapshots. Hold new admissions until
		// their proposed policy and its instructions resolve together.
		c = e.settings
	} else {
		e.mu.Lock()
		e.skills, e.settings, e.projects = skills, c, pp
		e.mu.Unlock()
	}
	for _, p := range pp {
		if p.Policy.ManualOnly {
			continue
		}
		if err = e.discover(ctx, p, skip); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", p.Name, err))
		}
	}
	rows, err = e.Store.QueryRun().OrderBy(orm.Asc("ID")).All(ctx)
	if err != nil {
		return err
	}
	e.mu.RLock()
	manualTotal := len(e.manual)
	manualPer := map[int]int{}
	for _, project := range e.manual {
		manualPer[int(project)]++
	}
	e.mu.RUnlock()
	total := 0
	per := map[int]int{}
	for _, r := range rows {
		if held(r.Status) {
			total++
			per[r.ProjectID]++
		}
	}
	for _, r := range rows {
		if skip[r.ID] {
			continue
		}
		p, err := e.Project(int64(r.ProjectID))
		if err != nil {
			continue
		}
		switch r.Status {
		case Tracking, Queued:
			if (refreshErr != nil || p.Policy.ManualOnly) && r.Policy == "" {
				continue
			}
			if r.Children != "" {
				var ids []int
				if x := json.Unmarshal([]byte(r.Children), &ids); x != nil {
					return x
				}
				all := true
				for _, id := range ids {
					if !slices.ContainsFunc(rows, func(child model.Run) bool {
						return child.ProjectID == r.ProjectID && child.IssueID == id && child.Status == Merged
					}) {
						all = false
						break
					}
				}
				if !all {
					continue
				}
			}
			// Each executing ticket reserves one runner across stages, including operator questions.
			if total >= c.MaxTickets || total+manualTotal >= c.MaxRunners || per[r.ProjectID] >= p.Policy.MaxTickets || per[r.ProjectID]+manualPer[r.ProjectID] >= p.Policy.MaxRunners {
				continue
			}
			t, known := tickets[r.ID]
			if !known {
				var err error
				t, err = e.Forge.Ticket(ctx, p.ID, int64(r.IssueID))
				if err != nil {
					problems = append(problems, err)
					continue
				}
			}
			if t.State != "opened" {
				continue
			}
			if r.Policy == "" && r.Children == "" && !slices.Contains(t.Labels, issues.Ready) {
				continue
			}
			var admitted Snapshot
			retry := r.Policy != "" && json.Unmarshal([]byte(r.Policy), &admitted) == nil && retryableReview(&r, admitted)
			if !retry {
				ok, err := e.eligible(ctx, p, t, r)
				if err != nil {
					problems = append(problems, err)
					continue
				}
				if !ok {
					continue
				}
			}
			if r.Policy == "" {
				s := Snapshot{Project: p.DisplayName(), Repo: p.Clone, DefaultBranch: p.Branch, Policy: p.Policy, Skills: selectedSkills(p.Policy, skills, p.Skills), Profiles: c.Profiles, Ticket: t}
				b, x := json.Marshal(s)
				if x != nil {
					return x
				}
				r.Policy = string(b)
			}
			r.Status = Running
			if err = r.Update(ctx, e.Store.Client); err != nil {
				return err
			}
			remove := []string{issues.Ready, issues.Changes}
			if retry {
				remove = append(remove, issues.Blocked)
			}
			if err = e.Forge.Labels(ctx, p.ID, t.ID, issues.Running, remove); err != nil {
				problems = append(problems, err)
			}
			total++
			per[r.ProjectID]++
		case Running, publishing, publishingAuth, Auth:
		default:
			continue
		}
		e.mu.Lock()
		workers := 0
		for _, project := range e.busy {
			if project == r.ProjectID {
				workers++
			}
		}
		for _, project := range e.manual {
			if project == int64(r.ProjectID) {
				workers++
			}
		}
		if _, running := e.busy[r.ID]; running || len(e.busy)+len(e.manual) >= c.MaxRunners || workers >= p.Policy.MaxRunners {
			e.mu.Unlock()
			continue
		}
		e.busy[r.ID] = r.ProjectID
		e.mu.Unlock()
		e.wg.Add(1)
		go func(r model.Run) {
			defer e.wg.Done()
			e.turn.Lock()
			defer e.turn.Unlock()
			x := e.step(ctx, &r)
			e.mu.Lock()
			delete(e.busy, r.ID)
			if x != nil {
				e.lastError = x.Error()
			}
			e.mu.Unlock()
		}(r)
	}
	return errors.Join(problems...)
}
func (e *Engine) discover(ctx context.Context, p issues.Project, skip map[int]bool) error {
	for _, label := range []string{issues.Ready, issues.Continue, issues.Changes} {
		ts, err := e.Forge.Tickets(ctx, p.ID, label)
		if err != nil {
			return err
		}
		for _, t := range ts {
			key := fmt.Sprintf("%d/%d", p.ID, t.ID)
			rows, x := e.Store.QueryRun().Where(orm.Eq("TicketKey", key)).All(ctx)
			if x != nil {
				return x
			}
			if len(rows) == 0 {
				if label != issues.Ready {
					continue
				}
				r := model.Run{TicketKey: key, ProjectID: int(p.ID), IssueID: int(t.ID), Title: t.Title, Status: Queued}
				if x = r.Create(ctx, e.Store.Client); x != nil {
					return x
				}
				continue
			}
			r := rows[0]
			if label == issues.Ready || skip[r.ID] || r.Status == Merged || r.Status == Closed || r.Status == IssueUnavailable {
				continue
			}
			e.mu.RLock()
			_, busy := e.busy[r.ID]
			e.mu.RUnlock()
			if busy {
				continue
			}
			if label == issues.Continue && r.Status == Waiting || label == issues.Changes && (r.Status == Ready || r.Status == Blocked) {
				notes, x := e.Forge.NotesFor(ctx, p.ID, t.ID)
				if x != nil {
					return x
				}
				last := latestOperatorNote(notes, r.NoteCursor)
				if last.ID == 0 {
					continue
				}
				wasReady := r.Status == Ready
				if label == issues.Changes {
					x = e.queueChanges(ctx, &r, last)
				} else {
					review, err := readReview(&r)
					if err != nil {
						return err
					}
					if review.pending() != "" {
						if !review.answer(last.Body) {
							continue
						}
						review.save(&r)
					}
					r.Feedback = last.Body
					r.NoteCursor = last.ID
					r.Detail = ""
					r.Status = Running
					x = r.Update(ctx, e.Store.Client)
				}
				if x != nil {
					return x
				}
				if wasReady && r.MergeRequest > 0 {
					if x = e.Forge.SetMRDraft(ctx, p.ID, issues.MR{ID: int64(r.MergeRequest)}, true); x != nil {
						skip[r.ID] = true
						return x
					}
				}
			}
			if r.Status == Queued || r.Status == Running {
				if x = e.Forge.Labels(ctx, p.ID, t.ID, issues.Running, []string{label, issues.ReadyToMerge, issues.NeedsInput, issues.Blocked}); x != nil {
					return x
				}
			}
		}
	}
	return nil
}
func (e *Engine) queueChanges(ctx context.Context, r *model.Run, note issues.Note) error {
	var s Snapshot
	if err := json.Unmarshal([]byte(r.Policy), &s); err != nil {
		return err
	}
	dev, ok := s.Policy.Developer()
	if !ok {
		return errors.New("change request needs a developer in workflow")
	}
	if r.Status == Blocked {
		r.Rounds = 0
	}
	review, err := readReview(r)
	if err != nil {
		return err
	}
	review.OperatorChange = note.Body
	review.save(r)
	r.Feedback = note.Body
	r.RepairTrigger = "Operator requested changes: " + note.Body
	r.NoteCursor = note.ID
	r.Detail = ""
	r.Position = s.Policy.Index(dev)
	r.Status = Queued
	return r.Update(ctx, e.Store.Client)
}

func latestOperatorNote(notes []issues.Note, cursor int64) issues.Note {
	var last issues.Note
	for _, n := range notes {
		if !n.System && n.ID > cursor && n.ID > last.ID {
			last = n
		}
	}
	return last
}

func (e *Engine) eligible(ctx context.Context, p issues.Project, t issues.Ticket, r model.Run) (bool, error) {
	plan, err := domain.ReadIssuePlan(t.Body)
	if err != nil {
		return false, err
	}
	if plan == nil {
		return true, nil
	}
	if plan.Execution == "tracking" && r.Children == "" {
		return false, nil
	}
	for _, dep := range plan.DependsOn {
		name, id, x := dep.Reference()
		if x != nil {
			return false, x
		}
		pid := p.ID
		if name != "" && name != p.Name {
			pid = 0
			for _, q := range e.Projects() {
				if q.Account == p.Account && q.Name == name {
					pid = q.ID
				}
			}
			if pid == 0 {
				return false, fmt.Errorf("dependency project %s is unavailable", name)
			}
		}
		if dep.RequiredState == "closed" {
			other, x := e.Forge.Ticket(ctx, pid, id)
			if x != nil || other.State != "closed" {
				return false, x
			}
		} else {
			rows, x := e.Store.QueryRun().Where(orm.Eq("TicketKey", fmt.Sprintf("%d/%d", pid, id))).All(ctx)
			if x != nil || len(rows) == 0 || rows[0].Status != Merged {
				return false, x
			}
		}
	}
	return true, nil
}
func (e *Engine) workspace(r *model.Run) string {
	return filepath.Join(e.Cfg.StateDir, "checkouts", fmt.Sprintf("%d-%d", r.ProjectID, r.IssueID))
}
