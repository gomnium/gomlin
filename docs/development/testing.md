# Development and verification

Run these commands from the repository root with Go 1.27, Git and a C compiler available.

| Command | Purpose |
| --- | --- |
| `make verify` | Check gofmt, run vet and execute the full race-enabled suite |
| `go test -count=1 ./...` | Run all functional tests without reusing previous test results |
| `go test ./internal/engine -run TestDraftThenSplitDependencyAndFinalReview` | Exercise planning, publication, child dependencies and final review |
| `make build` | Build the client and server with revision and timestamp |
| `make coverage` | Run instrumented tests and report statement coverage across packages |

The workflow tests drive a subprocess speaking ACP, local Git repositories and temporary SQLite databases. Provider tests check HTTP methods, labels, branches and commits against local fixtures. Use keyboard actions and visible state for TUI interaction tests. Reserve terminal screenshots for visual review.

For a timing measurement, use `time go test -race -count=1 ./...` and say whether Go's build cache is warm. The timeout bounds each test package. It does not predict the duration of a cold CI build. Include generated Ent/ORM code in the raw coverage report and identify it explicitly when comparing handwritten code.

## Functional checks

| Behavior | Tests to start with |
| --- | --- |
| Detached startup returns a reachable API address, rejects an unreachable child, explains preflight failure and can be retried | `TestDetachedStartup` and `TestDetachedRejectsUnreachableAPI` in `cmd/gomlin-server/lifecycle_test.go` |
| An operator reconnects, answers a question or requests changes | `cmd/gomlin-server/lifecycle_test.go`, `internal/api/actions_test.go`, `internal/tui/attention_test.go` |
| Planner and worker checkouts contain repository instructions and each admitted ticket keeps its policy | `internal/engine/checkout_policy_test.go` |
| A prepared ticket survives a restart and reaches manual merge | `internal/engine/flow_test.go` |
| A split draft creates child issues and respects their dependencies | `internal/engine/family_test.go`, `internal/planner/publish_test.go` |
| A bad candidate fails verification, a login expires or a repair reaches its budget | `internal/engine/repair_flow_test.go` |
| The GitLab adapter adds labels, resumes publication and matches pipelines to commits | `internal/issues/providers/gitlab/workflow_test.go` |
| The ACP adapter accepts the requested model and the agent gets its configured skills | `internal/acp/settings_test.go`, `internal/agent/skills_test.go` |

GitHub Actions runs `make verify build` on the head commit of each pull request and on pushes to `main`. On `main` it also runs `make coverage` and writes the total statement coverage to the workflow summary. The hosted runner downloads the Gomnium framework revision pinned in `go.mod` as a public Go dependency. Publish that revision with its original Git history when mirroring the framework to GitHub.

## Documentation

See [gomnium/Docs](https://github.com/gomnium/Docs) for the shared preview and deployment. Maintain guides here and add new topics to the [index](../guide.md).

Before deployment, the operator still needs to test live provider and ACP authentication, the installation's own credentials and CI pipelines, and manual merging on a test project.

Run the Paperless connector fixtures with `python3 -m unittest discover -s examples/workers -p "test_*.py"`. They exercise cursor pagination, accepted tag IDs and additive updates with a fake Paperless API.
