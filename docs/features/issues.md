# Issues, branches and verification

The server polls enrolled projects for open issues labeled `ai-ready`. A manually labeled issue goes through the same admission path as a planner-approved ticket. Each admitted ticket keeps a snapshot of the policy, skill text, profiles and issue it started with. See [the policy decision](../decisions/workflow/0004-policy-and-verification.md).

For a single ticket, the server prepares `gomlin/issue-<id>` from the target branch. The developer and reviewer have separate sessions in the same ticket checkout. Each receives the admitted issue in its prompt and can read its title and description from `.git/gomlin-ticket.json` in that checkout. Gomlin writes this file in Git’s metadata directory so it stays out of commits. After development the server publishes the working branch and opens or adopts its merge request. Before marking the candidate ready, it runs the project's verification command against that commit. A configured CI stage also waits for a successful pipeline for that same commit.

Tickets [reserve their configured capacity through questions](../decisions/workflow/0005-capacity-and-recovery.md). The dashboard reports the current stage and measured context for a connected session. **E** opens attention items. **F2** opens them while editing and preserves the text. An agent question appears on its provider issue. Reply in the TUI, or add a comment and apply `ai-continue`. The server resumes the saved stage. A server restart reuses the SQLite record and existing checkout. During shutdown, the server saves an active turn’s session, any recorded failure, and consumption of its repair trigger together. The server saves a newly queued repair’s trigger with its destination stage. If shutdown interrupts that write, the saved stage starts a fresh ACP session after restart.

For a split plan, each child has its own branch, MR, verification and configured review. Child MRs target the shared parent branch. A merge dependency waits for the actual merge. Once the children have merged, the parent MR is checked and offered for manual merge. For the default branch, its description includes a closing reference. A GitLab project with automatic issue closing enabled closes the parent on merge. For a non-default target, close the parent manually. An operator can request changes on a ready ticket using **R**, or add feedback to the issue and apply `ai-changes-requested`.

On startup and at each poll, the server checks tracked tickets, including blocked tickets. A linked MR merged into the ticket’s intended target moves the ticket to **History** as **Merged**. This includes squash merges and merges after the MR head changes during conflict resolution. An externally closed issue goes to **History** as **Closed** when its linked MR has no merge into the intended target.

An open issue with a closed, unmerged MR or an MR merged into another branch stays in **Overview**. The ticket detail shows the actual and intended branches when they differ. The server holds work while a closed or mismatched MR remains linked and releases any runner slot the ticket reserved. On startup and each poll, the server checks both tracked items when either lookup reports that its item is missing. A missing issue moves to **History** as **Issue unavailable** when its MR is absent, missing, or closed. A merge into the intended target still takes precedence. A closed issue with a missing MR appears as **Closed**.

A missing issue with an open linked MR stays in **Overview** as **Blocked**. The server restores Draft on the MR and retries any failed Draft update on a later poll.

An open issue with a missing linked MR stays in **Overview** as **Merge request unavailable**. The server releases its reserved runner slot and pauses workflow actions. If the MR returns open with the expected branches, the operator can request changes to resume work. Timeouts, server errors and explicit access denials on a required lookup preserve the recorded state for retry on a later poll.

A terminal ticket clears its attention item and keeps its repair count, saved sessions, token usage and costs. An active turn saves its session before the ticket enters History. The server skips pending pushes, handoffs and repairs after confirming the terminal outcome. See [external outcome reconciliation](../decisions/workflow/0010-external-outcomes.md).

The saved session ledger records workflow decisions and failure messages on the sessions that produced them. When bounded recovery or an operator change request queues a repair, the server retains the trigger until the repair session can record it. The server also retains the provider's merge request URL for the ticket dialog.

An ACP turn that returns `cancelled` pauses the ticket immediately. Starting a session can also fail before any turn runs. These interruptions release capacity and use zero additional repair rounds. When a cancelled turn included a declined tool permission, the detail identifies the tool category. Use **R** to supply revised instructions after resolving the blocker. [Operator interruptions](../decisions/workflow/0008-interrupted-turns.md) explains the recovery decision.

A verification, CI or other repairable agent failure enters bounded repair. A configured `policy.lead` can route it to a workflow role. Without a lead it routes to the declared developer. Exhausting the budget blocks that ticket and releases capacity. From the blocked ticket's details, **R** provides new instructions and authorizes another repair budget. An expired adapter login is held separately and retried on subsequent scans.

See [drafts and publication](../decisions/workflow/0003-provider-drafts.md) and [candidate verification and merging](../decisions/workflow/0004-policy-and-verification.md).

A developer or reviewer can send progress messages while working. Gomlin reads the
workflow decision from the last root assistant message. A missing or malformed
decision pauses the ticket with the reason in its session history. Existing
checkout edits are preserved and the pause consumes no code-repair round. A
repair reply that omits a required finding response records the missing ID in
that session. A review with validated open blockers records **Changes requested**
in History.

## Full and focused review

For planner-created work, each executable ticket has a numbered **Acceptance criteria** section. The planner describes an observable pass or fail outcome for each criterion. Manual issues can still enter the workflow through admission.

When the workflow has a reviewer, the first completed review examines the whole candidate. The reviewer reports all known blockers together with stable IDs and cites a numbered acceptance criterion or a regression introduced by the candidate. Suggestions and unrelated pre-existing bugs are recorded without scheduling repair.

Gomlin stores the reviewed commit and finding statuses with the ticket. Repair developers receive the open IDs and report the fix and verification evidence or the remaining failure for each. The next reviewer receives those findings and responses and inspects the diff between the last reviewed commit and the current candidate. CI repairs, operator requests and target updates that produce a candidate use the same focused review. The reviewer verifies behavior added by the operator request as well as the outstanding findings.

When focused review finds a previously missed acceptance failure in unchanged code, Gomlin asks the operator. Reply with `approve ID` or `decline ID`, using the finding ID in the question. Approval makes the finding a blocker. A declined finding stays out of repair while the failure is unchanged. If a later delta reintroduces the failure, the reviewer can reopen the same ID as a blocker with regression evidence, and Gomlin preserves the earlier decision. Gomlin advances through the configured stages in order. A saved review decision applies only to its reviewer stage and commit. If the MR head changes while an operator decision is pending, Gomlin preserves the finding decision and reviews the replacement commit before advancing. Merge readiness requires verification of the candidate with the current target commit and CI success for that candidate when configured.

Full and focused review prompts list the criterion IDs accepted by the server and include continuation lines and fenced examples, that belong to each criterion. Gomlin removes the list indentation and preserves literal tabs inside fenced examples, such as Makefile recipes. The citation correction prompt uses the same list. An operator request adds the next ID, which is unavailable for missed findings. When a reviewer cites an unknown ID, Gomlin sends the validation error and allowed IDs to the same session for one correction. The correction keeps the candidate, findings and evidence. A valid blocker follows the normal repair workflow. An invalid correction blocks the review and records the reason.

If a reviewer submits an existing finding ID as new, Gomlin gives the same session one chance to correct the decision and includes the ID and its saved status. For an open finding the reviewer retains any check already supplied, or returns one check with status `open` or `resolved` and supporting evidence. A resolved finding stays resolved when the candidate matches the review checkpoint. A later candidate can reopen the finding when it introduces a regression and the reviewer supplies observable evidence.

When a check has a duplicate ID, an ID that is no longer open, an invalid status or missing evidence, Gomlin reports the finding ID and reason. It gives the same reviewer session one chance to correct the checks against the saved open findings and the same candidate. The correction preserves the status and evidence of each valid check in the original reply. A valid check that leaves a finding open follows the regular developer repair workflow.

For a block caused by an unknown citation, an existing finding ID or an invalid finding check, including blocks saved before correction was available, use **Retry review** in the dashboard. Gomlin checks that the saved checkout and the open merge request still match the recorded candidate, then queues the reviewer at the saved stage. The retry preserves the repair count, review checkpoint and session history. If an adapter login expires while the reviewer retry runs, Gomlin holds the retry and resumes it on a later scan once authentication succeeds. If Gomlin cannot confirm the candidate, it reports the reason and leaves the ticket blocked.

Tickets with legacy free-form feedback establish a structured record at their next scheduled review. A blocker on a legacy ticket without numbered criteria needs regression evidence unless it cites a numbered operator criterion. Upgrade alone leaves blocked tickets, feedback, history and the repair count intact. See [review checkpoints](../decisions/workflow/0011-review-checkpoints.md).

## Merge request readiness

Gomlin opens the merge request as Draft when it publishes the developer's
changes. If an open MR already matches the enrolled repository, source branch
and intended target, Gomlin adopts it and confirms Draft before pushing the
candidate. If confirmation fails, publication resumes from the saved checkpoint
after a successful retry. If the source branch already has an open MR for a
different target, Gomlin holds the ticket and releases its runner slot.
The MR stays Draft during review, project verification, required CI and repairs,
and while the ticket is blocked.
Requesting changes on a ready ticket saves the feedback and withdraws
**Ready to merge** before trying to restore Draft. The next push waits until
GitLab confirms the Draft flag.

On each poll, Gomlin reconciles linked open MRs, including those on blocked
tickets. It restores Draft for unfinished tickets and holds work if either
branch differs from the intended branches. Closed and merged MRs are skipped
for Draft updates. If the head of a ready MR changes, Gomlin restores Draft
and runs the configured checks for the new commit. After a branch mismatch or
head change, polling retries removal of the old readiness label if the
provider still reports it. If GitLab fails to
clear Draft on an already verified candidate, polling retries the promotion
without reserving a runner while the head and branches still match. Before
clearing Draft again, polling also confirms required CI is currently successful
for that commit. While CI is pending, the MR stays Draft and the dashboard
withholds readiness. A change
request with a new operator comment takes precedence. Gomlin synchronizes the checkout to the
updated commit and passes the comment to the developer, then checks the
candidate the developer publishes. A stale change-request label leaves the
new commit on the regular verification path. Draft updates reuse the same MR
across restarts and provider errors. An expired login during publication or a
child merge shows **Login required**. After reauthentication, the server resumes
the saved workflow stage. Retrying a Draft update alone starts no agent and
uses no repair round.

Gomlin clears Draft when the current commit has passed configured review,
project verification and required CI, and the MR still points to that commit
and the intended branches. Gomlin checks the MR again after writing the issue's
readiness label. If the head changed during that write, Gomlin restores Draft
and queues checks for the new commit. After GitLab confirms readiness, the dashboard
shows **Ready to merge** for the operator. For split tickets, Gomlin clears
Draft on a verified child MR before merging it into the parent branch.
Transient provider errors retry the child merge at the saved stage.
If a merge attempt finds a new candidate on the intended branches, Gomlin
restores Draft and checks that commit before trying the merge again. Other
permanent merge rejections enter the ticket's bounded repair workflow.
After a child MR merges into the parent branch, polling closes the child issue.
If GitLab cannot close it, the ticket remains **Merged** and polling retries the
issue close, including after a server restart. Gomlin records completed
closures so an issue reopened by an operator stays open. For older runs whose
issue close was never recorded, polling checks the issue's state history
against the linked MR's merge time before closing it. An issue reopened since
the merge stays open. A failed history lookup is retried on a later poll.

See [GitLab's Draft merge request documentation](https://docs.gitlab.com/user/project/merge_requests/drafts/).
