# Issue providers

Gomlin supports GitLab groups and GitHub organizations through `issues.Provider`. The server discovers repositories per account and routes each ticket, Git operation and merge review through its owning account. The same planner, review and manual merge workflow applies to both. See [configuration and enrollment](../reference/configuration.md#connecting-more-accounts).

| Operation | Provider responsibilities |
| --- | --- |
| Discover | Authenticate, list eligible projects, fetch enrollment and resolve project policy |
| Plan and publish | Read and save draft issues, recover publication markers, link tasks and close or reopen issues |
| Operate | List tickets by label, add or remove workflow labels, read and post comments |
| Deliver | Ensure branches and Draft merge requests, confirm Draft transitions for the verified candidate, inspect its pipeline and merge an approved child into its integration branch |

Shared labels are defined in `internal/issues/labels.go`. A new provider must preserve unrelated labels, return stable project and issue identities and distinguish an open, closed and merged review. Use `issues.ErrNotFound` for missing tracked items and return access, transport and server failures separately. Implement tests against the provider's HTTP boundary. Include duplicate publication recovery and verification of the candidate commit and merge target.

Before pushing, publication looks up open MRs for the enrolled repository
and source branch. The provider
prefers an MR matching the intended target. If only a different target matches
the source, the provider returns that MR with a target mismatch so the engine
can hold the ticket. A provider wraps transient child merge errors with
`issues.ErrChildMergeRetry` so the engine can retry the verified merge.
Permanent rejections enter bounded recovery.
When reconciling a merged child from an older database, the provider reports
whether the issue was reopened since its linked MR merged. GitLab checks its
[paginated issue state events](https://docs.gitlab.com/api/resource_state_events/#list-project-issue-state-events)
against the MR's merge timestamp, recognizing both `opened` and `reopened`
events.

See [the provider decision](../decisions/providers/0002-provider-contract.md) and [workflow](issues.md).


Cross-project dependency references resolve inside the ticket’s configured account. Identically named projects on another connection cannot satisfy a dependency.

On GitHub, split plans use sub-issues and draft pull requests. The server reads project policy and skills at the same default-branch commit. It uses GraphQL draft transitions, confirms readiness against the verified head and target, and reads the commit's check and status rollup for CI. A missing rollup remains pending. The child merge carries the verified SHA and targets the parent integration branch. Operators merge the final pull request.

The adapter uses the [GitHub REST API for issues](https://docs.github.com/en/rest/issues), [pull requests](https://docs.github.com/en/rest/pulls/pulls) and the [GitHub GraphQL API](https://docs.github.com/en/graphql/reference). Adding a connection enables Gomlin operations on enrolled repositories. Publishing or synchronizing a GitLab repository to GitHub is a separate operator action.
