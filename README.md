# Gomlin

[![Go coverage](https://raw.githubusercontent.com/gomnium/Gomlin/coverage-badge/go-coverage.svg)](https://github.com/gomnium/Gomlin/actions/workflows/ci.yml)

Gomlin runs configurable agent workflows on Git repositories. Plan a ticket, save a draft or queue it, and review the verified merge request. The server owns the work. The terminal dashboard connects over HTTP. Connect GitLab groups and GitHub organizations to the same server and search their enrolled repositories in the project picker.

## Build

```sh
make verify build
./dist/gomlin-server --check-config --config examples/server.json
```

Use Go 1.27, Git, a C compiler for SQLite and access to the Gomnium module. To connect a server and client, follow the [installation guide](docs/getting-started.md).

- [Documentation and topic index](docs/guide.md)
- [Configuration and project enrollment](docs/reference/configuration.md)
- [Workflow and merge behavior](docs/features/issues.md)
- [Architecture decisions](docs/decisions/index.md)
- [Development and tests](docs/development/testing.md)

The [agent guide](AGENTS.md) maps a change to the relevant docs and source.
