# Architecture decision records

| ID | Area | Accepted decision |
| --- | --- | --- |
| 0001 | Runtime | [Run work on one server behind the client API](runtime/0001-server-api.md) |
| 0002 | Providers | [Keep issue and merge operations behind a provider](providers/0002-provider-contract.md) |
| 0003 | Workflow | [Store drafts as provider issues](workflow/0003-provider-drafts.md) |
| 0004 | Workflow | [Snapshot policy and verify each merge candidate](workflow/0004-policy-and-verification.md) |
| 0005 | Workflow | [Reserve capacity through questions and login interruptions](workflow/0005-capacity-and-recovery.md) |
| 0006 | Runtime | [Run ACP sessions in server-side Git checkouts](runtime/0006-acp-workspaces.md) |
| 0007 | Runtime | [Discover skills and run manual workers](runtime/0007-manual-workers-and-skills.md) |
| 0008 | Workflow | [Pause interrupted ticket turns](workflow/0008-interrupted-turns.md) |
| 0009 | Runtime | [Select developer permissions through ACP](runtime/0009-developer-access.md) |
| 0010 | Workflow | [Reconcile provider-confirmed ticket outcomes](workflow/0010-external-outcomes.md) |
| 0011 | Workflow | [Persist a review checkpoint for each ticket](workflow/0011-review-checkpoints.md) |
| 0012 | Providers | [Route projects across forge accounts](providers/0012-forge-accounts.md) |
| 0013 | Runtime | [Ship the client and server together on each host platform](runtime/0013-native-hosts.md) |

Use the next unused number across all areas. Place the record in the appropriate area folder. Include status, context, decision, rationale and consequences. Link it here and reference the affected public guide and implementation from the record. For a replacement, mark the previous record superseded and link both directions. Correct factual mistakes directly. Keep routine implementation details in the topic guide.
