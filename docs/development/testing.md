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

Edit Gomlin's Markdown and assets in `docs/`. The shared Gomnium documentation repository consumes these sources and owns the site build, validation and publication. To preview changes locally, install the pinned generator in a Python 3.11+ virtual environment and run it from the repository root.

```sh
python3 -m venv .venv
. .venv/bin/activate
python -m pip install -r requirements-docs.txt
python internal/scripts/build_docs.py serve
```

Use `python internal/scripts/build_docs.py build --strict` for a strict local preview in `site/`. The Markdown pages under `docs/` are the source. Add new topics to the [index](../guide.md) and `zensical.toml`. The [ADR register](../decisions/index.md) explains how to record and supersede decisions.

Before deployment, the operator still needs to test live provider and ACP authentication, the installation's own credentials and CI pipelines, and manual merging on a test project.

Run the Paperless connector fixtures with `python3 -m unittest discover -s examples/workers -p "test_*.py"`. They exercise cursor pagination, accepted tag IDs and additive updates with a fake Paperless API.

### Reusing the documentation landing page

The home page selects `product.html` in its Markdown front matter. The Read the docs button opens the topic index in `guide.md`. The shared landing header builds its Docs menu from the top-level pages in the Zensical navigation and uses the same theme switch as the guide.

To use the layout for another project, copy `overrides/product.html`, `docs/assets/stylesheets/landing.css`, and `docs/assets/javascripts/landing.js`. The header lives in `overrides/landing.html`, its landing partials in `overrides/partials/`, and `docs/assets/stylesheets/landing-header.css`. For the page contribution link and footer styling, also copy `overrides/main.html` and `docs/assets/stylesheets/docs.css`. Set `project.edit_uri` to your provider’s edit path for the docs source directory. Copy the theme and landing settings from `zensical.toml`, then set the site name, repository URL, guide link and artwork. Image and guide paths are relative to the generated site root so the same template works under a Pages project path.

In `project.extra.landing`, edit `topics` to change each footer link’s title, description, or destination. Set `docs_heading` for the section title and `guide` for the hero button. Copy `internal/scripts/build_docs.py` to include build information. The local preview shows a checkout-specific `local.<commit count>` label and the first eight characters of the commit hash.

Edit `project.site_description` for the permanent introduction beneath the title and `project.extra.landing.messages` for the rotating examples below it. The first line also appears with reduced motion or scripts disabled. Each theme has its own image, text, button and overlay colors. Gomlin uses the original Terminal Horizon illustration in both themes.

Edit `docs/roadmap.json` to update the proposed milestones. Each entry takes a `date` in `YYYY-MM-DD` format, a `title`, and a `description`. The docs build sorts them by date, keeping file order for ties. An empty array hides the section. Set `project.extra.landing.roadmap_file` to point another project at its own file.
