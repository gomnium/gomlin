# 0003 · Keep drafts in the issue provider

**Status** Accepted in v2.

**Context** An operator can start a ticket on a laptop and finish it later from another client. The provider already stores issue history.

**Decision** Save a draft as an open issue with the shared draft label. Reopening it in Gomlin starts a fresh planner session with its saved description. Closing a draft changes the issue's state and retains its label. Reopening the issue in the provider restores it to the picker.

**Rationale** The issue is durable and visible on every device. Retaining its ID and discussion makes a mistaken closure reversible.

**Consequences** Unsaved chat turns are temporary. A single-ticket publication updates the existing draft. Publishing a group of tasks records progress in a local journal so interrupted publication can resume.

[Ticket editor](../../../public/features/tui.md) · [Issue workflow](../../../public/features/issues.md)
