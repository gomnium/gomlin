# 0005 · Keep a ticket's slot while it needs an answer

**Status** Accepted in v2.

**Context** A worker can finish its turn by asking the operator a question. Operators need to know whether another ticket may start in the meantime.

**Decision** Count a running ticket, an open question and a login interruption against configured ticket and runner limits. Release the reservation when the ticket reaches manual merge review or exhausts its repair budget. Report live ACP worker processes separately.

**Rationale** Answering a question should let an admitted ticket continue in its reserved slot. Manual merge can take hours. Unrelated work can use that capacity while the operator reviews.

**Consequences** A dashboard can show one reserved runner and zero live workers. A repair-limit block affects the individual ticket. Operators can supply new instructions to authorize another repair budget.

[Issue workflow](../../../public/features/issues.md)
