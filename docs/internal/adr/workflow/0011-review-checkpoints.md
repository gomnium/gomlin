# 0011 · Persist a review checkpoint for each ticket

**Status** Accepted.

**Context** Repeating a full review for every candidate can consume repair rounds rediscovering old failures. Free-form feedback does not identify which findings remain open after a partial repair or which commit a reviewer examined before a restart.

**Decision** Store the last reviewed SHA, structured findings, operator decisions and developer responses with the ticket in SQLite. Run one full review at the first scheduled review. Scope later reviews to outstanding findings, operator-requested behavior and the delta from the saved SHA. Ask the operator to approve a missed acceptance failure in unchanged code before opening it as a blocker. Persist the candidate and target commit used for local verification and require configured CI for that candidate.

**Rationale** Exact revisions delimit the scope of a focused review. Stable IDs and persisted status let the developer repair one finding while keeping other findings visible and let the operator control whether a late discovery consumes a repair round.

**Consequences** Reviewers and repair developers return structured entries with their final work decision. The first scheduled review for a legacy ticket establishes the checkpoint using its free-form feedback. Existing blocked tickets retain their state across upgrade.

[Issue workflow](../../../public/features/issues.md) · [Candidate verification](0004-policy-and-verification.md)
