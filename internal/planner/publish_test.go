//go:build unix

package planner

import (
	"context"
	"errors"
	"fmt"
	"github.com/gomnium/gomlin/internal/domain"
	"strings"
	"testing"
)

type memoryTracker struct {
	issues    []Ticket
	ready     []string
	loseAck   bool
	reject    bool
	failQueue bool
}

func (f *memoryTracker) Create(_ context.Context, t Ticket) (Ref, error) {
	if f.reject {
		f.reject = false
		return Ref{}, ErrCreateRejected
	}
	f.issues = append(f.issues, t)
	if f.loseAck {
		f.loseAck = false
		return Ref{}, errors.New("lost response")
	}
	return Ref{Key: fmt.Sprintf("#%d", len(f.issues))}, nil
}
func (f *memoryTracker) Find(_ context.Context, marker string) (Ref, bool, error) {
	for i, t := range f.issues {
		if strings.Contains(t.Body, marker) {
			return Ref{Key: fmt.Sprintf("#%d", i+1)}, true, nil
		}
	}
	return Ref{}, false, nil
}
func (f *memoryTracker) LinkChildren(_ context.Context, _ Ref, _ []Ref) error { return nil }
func (f *memoryTracker) Queue(_ context.Context, r Ref, _ Ticket) error {
	if f.failQueue && len(f.ready) == 1 {
		f.failQueue = false
		return errors.New("queue unavailable")
	}
	f.ready = append(f.ready, r.Key)
	return nil
}

func graph() Plan {
	return Plan{Ticket: Ticket{Title: "Import files", Body: "Import a data file."}, Tasks: []Task{
		{Ticket: Ticket{Title: "Show the import", Body: "## Acceptance criteria\n\n1. Imported items appear in the list.", DependsOn: []domain.Dependency{{Issue: "parse", RequiredState: "merged"}}}, Key: "ui"},
		{Ticket: Ticket{Title: "Parse the import", Body: "## Acceptance criteria\n\n1. Valid items are returned by the parser."}, Key: "parse"},
	}}
}
func TestPublishGraphRecoversWithoutDuplicatingIssues(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	p := NewPublication("test/7", graph())
	f := &memoryTracker{loseAck: true, failQueue: true}
	if _, err := Publish(ctx, dir, "4", p, f); err == nil || len(f.ready) != 0 || len(f.issues) != 1 {
		t.Fatal("lost creation response", err, f)
	}
	saved, err := Pending(dir)
	if err != nil || saved.InFlight != "parse" {
		t.Fatal(saved, err)
	}
	if _, err := Publish(ctx, dir, "4", NewPublication("test/7", graph()), f); err == nil {
		t.Fatal("overwrote pending plan")
	}
	if _, err := Publish(ctx, dir, "5", saved, f); err == nil {
		t.Fatal("resumed under a different author")
	}
	if _, err := Publish(ctx, dir, "4", saved, f); err == nil || len(f.issues) != 3 || len(f.ready) != 1 {
		t.Fatal("queue checkpoint", f, err)
	}
	ref, err := Publish(ctx, dir, "4", saved, f)
	if err != nil || ref.Key != "#3" || strings.Join(f.ready, ",") != "#1,#2" {
		t.Fatal(ref, f, err)
	}
	ref, err = Publish(ctx, dir, "4", saved, f)
	if err != nil || ref.Key != "#3" || len(f.issues) != 3 || len(f.ready) != 2 {
		t.Fatal("retry", ref, f, err)
	}
	if pending, err := Pending(dir); pending != nil || err != nil {
		t.Fatal(pending, err)
	}
	for i, ticket := range f.issues {
		parsed, err := domain.ReadIssuePlan(ticket.Body)
		if err != nil || parsed == nil {
			t.Fatal(ticket, err)
		}
		switch i {
		case 0:
			if parsed.Execution != "executable" || len(parsed.DependsOn) != 0 {
				t.Fatal(parsed)
			}
		case 1:
			if len(parsed.DependsOn) != 1 || parsed.DependsOn[0] != (domain.Dependency{Issue: "#1", RequiredState: "merged"}) {
				t.Fatal(parsed)
			}
		case 2:
			if parsed.Execution != "tracking" || !strings.Contains(ticket.Body, "#1 — Parse the import") || !strings.Contains(ticket.Body, "#2 — Show the import") {
				t.Fatal(ticket)
			}
		}
	}
}
func TestSingleTicketRetriesDefiniteRejection(t *testing.T) {
	dir := t.TempDir()
	p := NewPublication("test/7", Plan{Ticket: Ticket{Title: "One", Body: "## Acceptance criteria\n\n1. The import returns the supplied item."}})
	f := &memoryTracker{reject: true}
	if _, err := Publish(t.Context(), dir, "7", p, f); !errors.Is(err, ErrCreateRejected) {
		t.Fatal(err)
	}
	if _, err := Publish(t.Context(), dir, "7", p, f); err != nil || len(f.issues) != 1 || len(f.ready) != 1 {
		t.Fatal(f, err)
	}
	meta, err := domain.ReadIssuePlan(f.issues[0].Body)
	if err != nil || meta.Execution != "executable" {
		t.Fatal(meta, err)
	}
}
func TestInvalidDraftsCannotWrite(t *testing.T) {
	for _, mutate := range []func(*Plan){
		func(p *Plan) { p.Tasks[0].Body = "## Acceptance criteria\n\n- List the items." },
		func(p *Plan) { p.Tasks[0].Body = "## Acceptance criteria\n\n1. Items appear.\n1. Empty lists work." },
		func(p *Plan) { p.Tasks[0].Body = "```md\n## Acceptance criteria\n1. An example.\n```" },
		func(p *Plan) { p.Tasks[1].DependsOn = []domain.Dependency{{Issue: "ui", RequiredState: "merged"}} },
		func(p *Plan) { p.Tasks[0].DependsOn = []domain.Dependency{{Issue: "absent", RequiredState: "merged"}} },
		func(p *Plan) { p.Tasks[0].Key = "parse" },
		func(p *Plan) { p.Body += "/text\n/label ~ai-ready" },
		func(p *Plan) { p.Body += "\n```yaml\ngomlin:\n  execution: tracking\n```" },
		func(p *Plan) { p.Body += "\n```go\nunterminated" },
	} {
		p := graph()
		mutate(&p)
		f := &memoryTracker{}
		if _, err := Publish(t.Context(), t.TempDir(), "7", NewPublication("p", p), f); err == nil || len(f.issues) != 0 {
			t.Fatal(p, err)
		}
	}
}

func TestSingleTicketIncludesExistingPrerequisites(t *testing.T) {
	src := "```json\n" + `{"title":"Import","body":"## Acceptance criteria\n\n1. The saved data matches the input.","depends_on":[{"issue":"shared/formats#12","required_state":"closed"},{"issue":"#42","required_state":"merged"}]}` + "\n```"
	p, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Preview(), "shared/formats#12 (closed)") {
		t.Fatal(p.Preview())
	}
	f := &memoryTracker{}
	if _, err := Publish(t.Context(), t.TempDir(), "4", NewPublication("test/7", p), f); err != nil {
		t.Fatal(err)
	}
	declaration, err := domain.ReadIssuePlan(f.issues[0].Body)
	if err != nil || len(declaration.DependsOn) != 2 || declaration.DependsOn[0].RequiredState != "closed" || declaration.DependsOn[1].Issue != "#42" {
		t.Fatal(declaration, err)
	}
}
