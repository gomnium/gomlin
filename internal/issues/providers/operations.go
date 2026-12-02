package providers

import (
	"context"
	"github.com/gomnium/gomlin/internal/issues"
)

func (r *Router) EnsureBranch(ctx context.Context, pid int64, branch, ref string) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.EnsureBranch(ctx, dest.native, branch, ref)
}

func (r *Router) MergeChild(ctx context.Context, pid int64, id, parent int64, head, final string) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.MergeChild(ctx, dest.native, id, parent, head, final)
}

func (r *Router) ReopenTicket(ctx context.Context, pid int64, id int64) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.ReopenTicket(ctx, dest.native, id)
}

func (r *Router) CloseTicket(ctx context.Context, pid int64, id int64) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.CloseTicket(ctx, dest.native, id)
}

func (r *Router) ChildIssueReopened(ctx context.Context, pid int64, id, mr int64) (bool, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return false, err
	}
	return dest.forge.ChildIssueReopened(ctx, dest.native, id, mr)
}

func (r *Router) Link(ctx context.Context, pid int64, root int64, children []int64) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.Link(ctx, dest.native, root, children)
}

func (r *Router) FindMarker(ctx context.Context, pid int64, marker string) (issues.Ticket, bool, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.Ticket{}, false, err
	}
	return dest.forge.FindMarker(ctx, dest.native, marker)
}

func (r *Router) Tickets(ctx context.Context, pid int64, label string) ([]issues.Ticket, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return nil, err
	}
	return dest.forge.Tickets(ctx, dest.native, label)
}

func (r *Router) Ticket(ctx context.Context, pid int64, id int64) (issues.Ticket, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.Ticket{}, err
	}
	return dest.forge.Ticket(ctx, dest.native, id)
}

func (r *Router) Save(ctx context.Context, pid int64, id int64, title, body, label string) (issues.Ticket, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.Ticket{}, err
	}
	return dest.forge.Save(ctx, dest.native, id, title, body, label)
}

func (r *Router) Labels(ctx context.Context, pid int64, id int64, add string, remove []string) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.Labels(ctx, dest.native, id, add, remove)
}

func (r *Router) Comment(ctx context.Context, pid int64, id int64, body string) (int64, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return 0, err
	}
	return dest.forge.Comment(ctx, dest.native, id, body)
}

func (r *Router) NotesFor(ctx context.Context, pid int64, id int64) ([]issues.Note, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return nil, err
	}
	return dest.forge.NotesFor(ctx, dest.native, id)
}

func (r *Router) FindOpenMR(ctx context.Context, pid int64, source, target string) (issues.MR, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.MR{}, err
	}
	return dest.forge.FindOpenMR(ctx, dest.native, source, target)
}

func (r *Router) EnsureMR(ctx context.Context, pid int64, source, target, title, body string) (issues.MR, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.MR{}, err
	}
	return dest.forge.EnsureMR(ctx, dest.native, source, target, title, body)
}

func (r *Router) GetMR(ctx context.Context, pid int64, id int64) (issues.MR, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return issues.MR{}, err
	}
	return dest.forge.GetMR(ctx, dest.native, id)
}

func (r *Router) SetMRDraft(ctx context.Context, pid int64, expected issues.MR, draft bool) error {
	dest, err := r.lookup(pid)
	if err != nil {
		return err
	}
	return dest.forge.SetMRDraft(ctx, dest.native, expected, draft)
}

func (r *Router) PipelineState(ctx context.Context, pid int64, id int64, head string) (string, error) {
	dest, err := r.lookup(pid)
	if err != nil {
		return "", err
	}
	return dest.forge.PipelineState(ctx, dest.native, id, head)
}
