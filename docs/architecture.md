# Architecture and source map

A client can disconnect while a job continues. The server process holds the scheduler, credentials, saved run records and checkouts. A subsequent client reads the current state from the same API.

| Responsibility | Source in the repository |
| --- | --- |
| Server preflight, per-state-directory lock and lifecycle | `cmd/gomlin-server` |
| Terminal entry point, HTTP client, dialogs and key bindings | `cmd/gomlin`, `internal/client`, `internal/tui` |
| Authenticated routes and JSON representations | `internal/api`, `internal/protocol` |
| Config loading, project overrides and role validation | `internal/config` |
| Provider contract, workflow labels, account routing and forge adapters | `internal/issues`, `internal/issues/providers`, `internal/issues/providers/gitlab`, `internal/issues/providers/github` |
| Admission, capacity, checkout, verification and merge tracking | `internal/engine` |
| ACP subprocesses, role skills, context and cost accounting | `internal/acp`, `internal/agent`, `internal/pricing` |
| Dependency declarations, planner proposals and publication recovery | `internal/domain`, `internal/planner` |
| Repair routing, SQLite run model and atomic journal writes | `internal/recovery`, `internal/model`, `internal/state` |

The provider stores tickets, labels, comments and merge requests. SQLite stores execution state and the policy snapshot. Publication journals record progress while an approved plan becomes one or more provider issues. A planning checkout lives under `state_dir/planning` and is removed when the interactive session closes. A ticket checkout under `state_dir/checkouts` survives a server restart.

Manual tasks use isolated workspaces and a per-task checkpoint. See [manual workers](features/workers.md) and the [skill and workspace decision](decisions/runtime/0007-manual-workers-and-skills.md).

After changing the run model in `internal/model/run.go`, run `make generate` to regenerate the Gomnium ORM and Ent bindings, then run the model and workflow tests.

Read the [server boundary decision](decisions/runtime/0001-server-api.md) and the [provider decision](decisions/providers/0002-provider-contract.md) before changing ownership between packages.
