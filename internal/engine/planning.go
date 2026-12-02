package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/agent"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
	"github.com/gomnium/gomlin/internal/model"
	"github.com/gomnium/gomlin/internal/planner"
	"github.com/gomnium/gomlin/internal/protocol"
	"github.com/gomnium/gomnium/orm"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type Message = protocol.Message
type Conversation = protocol.Conversation
type conversation struct {
	mu                 sync.Mutex
	view               Conversation
	profile            config.Profile
	draftTitle         string
	saved              *protocol.SaveResult
	drafting           *agent.Session
	lastDraft          bool
	agent              *agent.Session
	skills             map[string]string
	project            issues.Project
	cancel             context.CancelFunc
	ctx                context.Context
	dir                string
	pub                *planner.Publication
	needsDraftQuestion bool
	writing            bool
	closed             bool
	wg                 sync.WaitGroup
}
type Planner struct {
	draftWrites sync.Mutex
	e           *Engine
	mu          sync.Mutex
	sessions    map[string]*conversation
}

func NewPlanner(e *Engine) *Planner { return &Planner{e: e, sessions: map[string]*conversation{}} }
func (p *Planner) get(id string) (*conversation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.sessions[id]
	if !ok {
		return nil, errors.New("unknown planner session")
	}
	return v, nil
}
func (p *Planner) Open(ctx context.Context, pid, draft int64) (Conversation, error) {
	p.e.turn.Lock()
	defer p.e.turn.Unlock()
	project, e := p.e.Project(pid)
	if e != nil {
		return Conversation{}, e
	}
	if project.Policy.ManualOnly {
		return Conversation{}, errors.New("this project runs manual worker tasks only")
	}
	journalDir := filepath.Join(p.e.Cfg.StateDir, "publications", strconv.FormatInt(pid, 10))
	pending, err := planner.Pending(journalDir)
	if err != nil {
		return Conversation{}, err
	}
	if pending != nil {
		if pending.Scope != fmt.Sprint(pid) || pending.Author != "operator" {
			return Conversation{}, errors.New("pending publication belongs to another project or operator")
		}
		life, cancel := context.WithCancel(p.e.ctx)
		id := rand.Text()
		v := &conversation{ctx: life, cancel: cancel, project: project, pub: pending, view: Conversation{ID: id, Project: pid, Draft: pending.Draft, Preview: &pending.Plan, Activity: "Resume approved publication"}}
		p.mu.Lock()
		p.sessions[id] = v
		p.mu.Unlock()
		return p.Get(id)
	}
	var initial, draftTitle string
	if draft != 0 {
		t, x := p.e.Forge.Ticket(ctx, pid, draft)
		if x != nil {
			return Conversation{}, x
		}
		if !slices.Contains(t.Labels, issues.Draft) || t.State != "opened" {
			return Conversation{}, errors.New("select an open draft")
		}
		initial, draftTitle = t.Body, t.Title
	}
	life, cancel := context.WithCancel(p.e.ctx)
	account := p.e.Cfg.Connections()[project.Account]
	life = gitContext(life, project.Clone, account.URL, account.TokenFile)
	id := rand.Text()
	root := filepath.Join(p.e.Cfg.StateDir, "planning", id)
	dir := filepath.Join(root, "repo")
	v := &conversation{ctx: life, cancel: cancel, dir: dir, draftTitle: draftTitle, needsDraftQuestion: draft != 0, project: project, skills: selectedSkills(project.Policy, p.e.skills, project.Skills), view: Conversation{ID: id, Project: pid, Draft: draft, Input: initial, Busy: true, Activity: "Opening project and ACP session"}}
	profiles := p.e.settings.Profiles
	v.profile = profiles[project.Policy.Roles[project.Policy.Planner].Agent]
	p.mu.Lock()
	p.sessions[id] = v
	v.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer v.wg.Done()
		x := checkout(life, dir, project.Clone, project.Policy.Target, project.Policy.Target)
		var a *agent.Session
		if x == nil {
			r := project.Policy.Roles[project.Policy.Planner]
			a, x = agent.Open(life, dir, r, profiles[r.Agent])
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		v.view.Busy = false
		if x != nil {
			v.view.Error = x.Error()
			v.view.Activity = "Planner unavailable"
			return
		}
		v.agent = a
		v.view.Connected = true
		v.view.Activity = "ACP connected"
	}()
	return p.Get(id)
}
func (p *Planner) Get(id string) (Conversation, error) {
	s, e := p.get(id)
	if e != nil {
		return Conversation{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.view
	v.Messages = slices.Clone(v.Messages)
	if s.agent != nil {
		active := s.agent
		if s.drafting != nil {
			active = s.drafting
		}
		a, u := active.Status()
		if !s.lastDraft || s.drafting != nil {
			v.Usage = u
		}
		v.Connected = a.Connected
		if a.Detail != "" && v.Busy {
			v.Activity = a.Detail
		}
	}
	return v, nil
}
func (p *Planner) Send(id, text string) error { return p.SendTask(id, text, config.Clarify) }
func (p *Planner) SendTask(id, text, task string) error {
	if task == "" {
		task = config.Clarify
	}
	if task != config.Clarify && task != config.Draft {
		return errors.New("unknown planning task")
	}
	s, e := p.get(id)
	if e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.writing || s.saved != nil || s.view.Busy || s.agent == nil {
		return errors.New("planner is unavailable or busy")
	}
	if task == config.Draft && strings.TrimSpace(text) == "" && (len(s.view.Messages) > 0 || s.view.Input != "") {
		text = "Prepare a ticket proposal from our discussion."
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("write a request or reply")
	}
	role := s.project.Policy.Roles[s.project.Policy.Planner]
	_, clarifyBound := role.SkillsByTask[config.Clarify]
	_, draftBound := role.SkillsByTask[config.Draft]
	explicit := clarifyBound || draftBound
	discussion := task == config.Clarify && s.needsDraftQuestion
	prompt := text
	if task == config.Draft {
		history, err := json.Marshal(s.view.Messages)
		if err != nil {
			return err
		}
		prompt = agent.Instructions(role.ForTask(task), s.skills) + "\n" + planner.ProposalPrompt + "\nPrepare the ticket proposal now. Saved draft and conversation follow as context.\n" + s.view.Input + "\n" + string(history) + "\nOperator request:\n" + text
		if s.view.Preview != nil {
			previous, _ := json.Marshal(s.view.Preview)
			prompt += "\nPrevious proposal:\n" + string(previous)
		}
	} else if len(s.view.Messages) == 0 || discussion || explicit || s.view.Preview != nil {
		instructions := agent.Instructions(role.ForTask(task), s.skills)
		if explicit {
			instructions += "\nClarify the ticket with the operator. Ask focused questions or summarize readiness. The operator requests a structured proposal separately."
		} else {
			instructions += "\n" + planner.ProposalPrompt
		}
		if discussion {
			instructions += "\n" + draftQuestionPrompt
		}
		if s.view.Preview != nil {
			b, _ := json.Marshal(s.view.Preview)
			instructions += "\nPrevious proposal:\n" + string(b)
		}
		prompt = instructions + "\nOperator request:\n" + text
	}
	s.lastDraft = false
	s.view.Messages = append(s.view.Messages, Message{Role: "You", Text: text})
	s.view.Busy = true
	s.view.Preview = nil
	s.pub = nil
	s.view.Activity = "Waiting for planner"
	s.view.Error = ""
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		var reply string
		var preview *planner.Plan
		var err error
		if task == config.Draft {
			var draft *agent.Session
			draft, err = agent.Open(s.ctx, s.dir, role, s.profile)
			if err == nil {
				defer draft.Close()
				s.mu.Lock()
				s.drafting = draft
				s.mu.Unlock()
				reply, preview, err = plannerTurn(s.ctx, draft, prompt, false)
				s.mu.Lock()
				_, s.view.Usage = draft.Status()
				s.drafting = nil
				s.lastDraft = true
				s.mu.Unlock()
				if err == nil && preview == nil {
					err = errors.New("planner returned no ticket proposal; clarify the request and prepare it again")
				}
			}
		} else {
			reply, preview, err = plannerTurn(s.ctx, s.agent, prompt, discussion)
			if explicit && preview != nil {
				reply = preview.Title + "\n" + preview.Body
				preview = nil
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.view.Busy = false
		s.view.Activity = "ACP connected"
		if err != nil {
			s.view.Error = err.Error()
			return
		}
		s.view.Preview = preview
		s.needsDraftQuestion = false
		if reply != "" {
			s.view.Messages = append(s.view.Messages, Message{Role: "Planner", Text: reply})
		}
	}()
	return nil
}

// A saved description starts a fresh conversation. Even a complete draft can
// contain an assumption the operator wants to revisit.
const draftQuestionPrompt = "This is a reopened draft. For this turn use the configured planning skills to ask the operator a specific question about the supplied draft. If its requirements appear complete, ask them to confirm a concrete choice or assumption. Put each question on its own line ending with a question mark, then wait for their reply. Leave ticket formatting for a later turn."

func plannerTurn(ctx context.Context, session *agent.Session, prompt string, discussion bool) (string, *planner.Plan, error) {
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := session.Prompt(ctx, prompt)
		if err != nil {
			return "", nil, err
		}
		message, plan, err := planner.ReadReply(raw)
		if !discussion {
			if err == nil && message == "" && plan == nil {
				err = errors.New("the planner returned an empty reply")
			}
			return message, plan, err
		}
		if err == nil && hasDraftQuestion(message) {
			return message, nil, nil
		}
		prompt = draftQuestionPrompt
	}
	return "", nil, errors.New("the planner returned no draft question after a retry; send a reply to try again")
}

// A literal like the dashboard's `?` shortcut is not a question.
func hasDraftQuestion(message string) bool {
	for line := range strings.SplitSeq(message, "\n") {
		line = strings.TrimRight(strings.TrimSpace(line), "*_")
		if strings.HasSuffix(line, "?") || strings.HasSuffix(line, "？") || strings.HasSuffix(line, "؟") {
			return true
		}
	}
	return false
}

func (p *Planner) Close(id string) error {
	p.mu.Lock()
	s := p.sessions[id]
	if s == nil {
		p.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	if s.writing {
		s.mu.Unlock()
		p.mu.Unlock()
		return errors.New("publication is in progress")
	}
	s.closed = true
	delete(p.sessions, id)
	s.cancel()
	s.mu.Unlock()
	p.mu.Unlock()
	s.wg.Wait()
	if s.agent != nil {
		s.agent.Close()
	}
	if s.dir == "" {
		return nil
	}
	return os.RemoveAll(filepath.Dir(s.dir))
}
func (p *Planner) Stop() {
	p.mu.Lock()
	var ids []string
	for id := range p.sessions {
		ids = append(ids, id)
	}
	p.mu.Unlock()
	for _, id := range ids {
		_ = p.Close(id)
	}
}
func (p *Planner) CloseDraft(ctx context.Context, project, draft int64) error {
	if _, err := p.e.Project(project); err != nil {
		return err
	}
	p.draftWrites.Lock()
	defer p.draftWrites.Unlock()
	pending, err := planner.Pending(filepath.Join(p.e.Cfg.StateDir, "publications", strconv.FormatInt(project, 10)))
	if err != nil {
		return err
	}
	if pending != nil && pending.Draft == draft {
		return errors.New("draft belongs to a publication in progress")
	}
	t, err := p.e.Forge.Ticket(ctx, project, draft)
	if err != nil {
		return err
	}
	if !t.IsOpenDraft() {
		return errors.New("issue is no longer an open draft")
	}
	return p.e.Forge.CloseTicket(ctx, project, draft)
}

func (p *Planner) Save(ctx context.Context, id, action, input string) (protocol.SaveResult, error) {
	s, e := p.get(id)
	if e != nil {
		return protocol.SaveResult{}, e
	}
	s.mu.Lock()
	if s.saved != nil {
		result := *s.saved
		s.mu.Unlock()
		return result, nil
	}
	if s.view.Busy || s.writing || s.closed {
		s.mu.Unlock()
		return protocol.SaveResult{}, errors.New("planner session is busy")
	}
	s.writing = true
	v := s.view
	var sessionTitle string
	if action == "draft" && s.agent != nil {
		activity, _ := s.agent.Status()
		sessionTitle = activity.Title
	}
	if s.pub == nil && v.Preview != nil {
		s.pub = planner.NewPublication(fmt.Sprint(v.Project), *v.Preview)
		s.pub.Draft = v.Draft
	}
	pub := s.pub
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.writing = false; s.mu.Unlock() }()
	if _, e = p.e.Project(v.Project); e != nil {
		return protocol.SaveResult{}, e
	}
	if v.Draft != 0 {
		p.draftWrites.Lock()
		defer p.draftWrites.Unlock()
	}
	var result protocol.SaveResult
	switch action {
	case "draft":
		text := strings.TrimSpace(input)
		proposalTitle := ""
		if text == "" && v.Preview != nil {
			proposalTitle = v.Preview.Title
			text = v.Preview.Body
			for _, t := range v.Preview.Tasks {
				text += "\n\n## " + t.Title + "\n" + t.Body
				for _, d := range t.DependsOn {
					text += "\nDepends on " + d.Issue + " (" + d.RequiredState + ")"
				}
			}
		}
		if text == "" {
			for _, m := range v.Messages {
				text += m.Role + "\n" + m.Text + "\n\n"
			}
			text = strings.TrimSpace(text)
		}
		if text == "" {
			text = strings.TrimSpace(v.Input)
		}
		if text == "" {
			return protocol.SaveResult{}, errors.New("draft needs a description")
		}
		request := text
		for _, msg := range v.Messages {
			if msg.Role == "You" {
				request = msg.Text
				break
			}
		}
		title := planner.DraftTitle(s.draftTitle, sessionTitle, proposalTitle, request)
		t, x := p.e.Forge.Save(ctx, v.Project, v.Draft, title, text, issues.Draft)
		if x != nil {
			return protocol.SaveResult{}, x
		}
		result = protocol.SaveResult{URL: t.URL, Issue: t.ID}
	case "queue":
		if pub == nil {
			return protocol.SaveResult{}, errors.New("review a planner proposal before queuing")
		}
		tracker := &publication{engine: p.e, project: v.Project, draft: v.Draft}
		dir := filepath.Join(p.e.Cfg.StateDir, "publications", strconv.FormatInt(v.Project, 10))
		if v.Draft != 0 {
			pending, err := planner.Pending(dir)
			if err != nil {
				return protocol.SaveResult{}, err
			}
			if pending == nil {
				t, err := p.e.Forge.Ticket(ctx, v.Project, v.Draft)
				if err != nil {
					return protocol.SaveResult{}, err
				}
				if !t.IsOpenDraft() {
					return protocol.SaveResult{}, errors.New("issue is no longer an open draft")
				}
			}
		}
		ref, x := planner.Publish(ctx, dir, "operator", pub, tracker)
		if x != nil {
			return protocol.SaveResult{}, x
		}
		issue, _ := number(ref)
		result = protocol.SaveResult{URL: ref.URL, Issue: issue}
		p.e.Wake()
	default:
		return protocol.SaveResult{}, errors.New("unknown planner action")
	}
	s.mu.Lock()
	s.saved = &result
	s.view.Published = result.URL
	s.mu.Unlock()
	return result, nil
}

type publication struct {
	engine         *Engine
	project, draft int64
}

func ref(t issues.Ticket) planner.Ref { return planner.Ref{Key: fmt.Sprintf("#%d", t.ID), URL: t.URL} }
func (w *publication) Find(ctx context.Context, marker string) (planner.Ref, bool, error) {
	t, ok, e := w.engine.Forge.FindMarker(ctx, w.project, marker)
	return ref(t), ok, e
}
func (w *publication) Create(ctx context.Context, t planner.Ticket) (planner.Ref, error) {
	var id int64
	if strings.HasSuffix(t.Body, ":root -->") {
		id = w.draft
	}
	x, e := w.engine.Forge.Save(ctx, w.project, id, t.Title, t.Body, "")
	return ref(x), e
}
func number(ref planner.Ref) (int64, error) {
	return strconv.ParseInt(strings.TrimPrefix(ref.Key, "#"), 10, 64)
}
func (w *publication) LinkChildren(ctx context.Context, root planner.Ref, children []planner.Ref) error {
	p, e := number(root)
	if e != nil {
		return e
	}
	ids := make([]int64, len(children))
	for i, c := range children {
		ids[i], e = number(c)
		if e != nil {
			return e
		}
	}
	if e = w.engine.Forge.Link(ctx, w.project, p, ids); e != nil {
		return e
	}
	// Persist the entire family before any child receives the ready label.
	w.engine.turn.Lock()
	defer w.engine.turn.Unlock()
	for _, id := range append(slices.Clone(ids), p) {
		key := fmt.Sprintf("%d/%d", w.project, id)
		rows, e := w.engine.Store.QueryRun().Where(orm.Eq("TicketKey", key)).All(ctx)
		if e != nil {
			return e
		}
		if len(rows) > 0 {
			continue
		}
		t, e := w.engine.Forge.Ticket(ctx, w.project, id)
		if e != nil {
			return e
		}
		r := model.Run{TicketKey: key, ProjectID: int(w.project), IssueID: int(id), Title: t.Title, Family: int(p), Status: Queued}
		if id == p {
			r.Family = 0
			r.Status = Tracking
			b, _ := json.Marshal(ids)
			r.Children = string(b)
		}
		if e = r.Create(ctx, w.engine.Store.Client); e != nil {
			return e
		}
	}
	return nil
}
func (w *publication) Queue(ctx context.Context, key planner.Ref, expected planner.Ticket) error {
	id, e := number(key)
	if e != nil {
		return e
	}
	t, e := w.engine.Forge.Ticket(ctx, w.project, id)
	if e != nil {
		return e
	}
	if t.State != "opened" || t.Title != expected.Title || t.Body != expected.Body {
		return errors.New("issue changed since approval")
	}
	return w.engine.Forge.Labels(ctx, w.project, id, issues.Ready, []string{issues.Draft})
}
