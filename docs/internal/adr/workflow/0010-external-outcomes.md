# 0010 · Reconcile provider-confirmed ticket outcomes

**Status** Accepted.

**Context** An operator can close an issue or merge a linked MR while Gomlin holds a ticket at any stage. The provider can change the source head during conflict resolution or create a squash commit. The saved run still owns the ticket’s execution history.

**Decision** Poll the provider for tracked tickets and record a merge when the linked MR has merged into the ticket’s intended target. Record a closure when the issue is closed and there is no matching merge. Leave an open issue in Overview and report any merge target mismatch in its detail. Keep the candidate and base checks from [decision 0004](0004-policy-and-verification.md) for Gomlin’s verification and merge operations.

**Rationale** The provider confirms what happened to the linked MR. The checkout and verification record establish what Gomlin tested and can publish or merge.

**Consequences** History retains the original run, sessions, usage, costs and repair count. A worker saves the active turn before the terminal transition and skips follow-up work. A failed lookup leaves the current state for a later poll.

[Issue workflow](../../../public/features/issues.md) · [Dashboard](../../../public/features/tui.md)
