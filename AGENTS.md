# Developing Gomlin

Gomlin orchestrates a Git workflow for repositories the operator trusts. GitLab is the first issue and merge-request provider. Keep provider-specific endpoints, payloads and terminology in the adapter or its documentation.

Start at the [documentation index](docs/public/guide.md). Read the relevant topic, its [architecture decisions](docs/internal/adr/index.md) and the implementation before proposing changes. A planner should inspect the relevant code and tests before asking the operator about behavior the repository already defines.

| Changing | Start here |
| --- | --- |
| API, TUI, server ownership or storage | [Architecture](docs/public/architecture.md) |
| Enrollment, profiles, skills or policy | [Configuration](docs/public/reference/configuration.md) and [ACP](docs/public/features/acp.md) |
| Tickets, providers, verification or merges | [Issue workflow](docs/public/features/issues.md) and [provider contract](docs/public/features/providers.md) |
| Operators' shortcuts and dialogs | [Dashboard](docs/public/features/tui.md) and `internal/tui/keys.go` |
| Failure handling or test coverage | [Testing](docs/public/development/testing.md) |

Keep durable scheduling, checkouts, verification and provider writes on the server. The TUI uses its API. Keep agent instructions separate from orchestration. The operator merges the project target branch. Preserve the exact candidate and base identities when verifying changes. Keep credentials out of model prompts, repository URLs, logs and archives. Prefer the Go standard library unless a dependency solves a concrete requirement.

Update the affected guide under `docs/public/` with the code. Write requirements and architectural rationale under [`docs/internal/`](docs/internal/README.md). For a lasting architectural change, add or supersede a numbered [ADR](docs/internal/adr/index.md), record its rationale and consequences, and link back to the affected public guide.

## Workflow roles

Apply the project skills and the linked documentation within the responsibilities of the assigned role.

**Developer** — For a bug or behavior change, write or update a test and observe it fail for the expected reason. Implement the change and watch that test pass. Use local Git repositories, temporary SQLite databases and fake provider/ACP endpoints in tests. Keep paid agents and live provider credentials out of the suite.

Before handoff, run `gofmt` on changed Go files and run `make verify build` on the final working tree in the developer sandbox. Fix failures in this session and rerun the check after the last edit. Report the command and result in the handoff. When the workflow has a reviewer, leave the independent review to that stage and skip any spec, standards or code-review subagents.

**Reviewer** — Use read-only inspection such as `git diff` and `git show`. Read the ticket, the candidate diff, its tests and the available verification results. Check that the change satisfies the ticket and that its tests would catch a regression. Leave the checkout untouched. Do not run, delegate or request permission for formatting, tests or builds. Return `changes` with a specific finding the developer can act on, or `done` when the review passes.

**CI** — Independently verify the published commit. Gomlin tracks the pipeline for that commit after review. The operator makes the final merge.
