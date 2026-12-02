# 0004 · Snapshot ticket policy and verify the merge candidate

**Status** Accepted in v2.

**Context** Project settings can change while work is running. A successful test for an older commit gives no evidence about a newer candidate.

**Decision** Capture the effective role sequence, profiles, skills and policy at ticket admission. Execute verification in the ticket checkout and associate it with the candidate SHA. If the workflow includes CI, require success for that SHA. A child can merge automatically into its plan branch. The operator decides the final merge to the project target.

**Rationale** Retries stay reproducible and independent subtasks can progress without giving the agent authority to merge the release target.

**Consequences** Policy changes apply on subsequent admissions. Updating a candidate requires fresh verification. Failed checks can consume the configured repair budget. Exhausting it blocks that ticket and releases capacity for other work.

[Configuration](../../../public/reference/configuration.md) · [Issue workflow](../../../public/features/issues.md)
