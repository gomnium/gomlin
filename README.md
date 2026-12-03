# Gomlin

[![Go coverage](https://raw.githubusercontent.com/gomnium/Gomlin/coverage-badge/go-coverage.svg)](https://github.com/gomnium/Gomlin/actions/workflows/ci.yml)

Gomlin runs configurable agent workflows on Git repositories. Plan a ticket, save a draft or queue it, and review the verified merge request. The server owns the work. The terminal dashboard connects over HTTP. Connect GitLab groups and GitHub organizations to the same server and search their enrolled repositories in the project picker.

## Downloads

The [latest main build](https://github.com/gomnium/Gomlin/releases/latest) includes the commit ID and SHA-256 checksums. Each archive contains both executables and a `server.example.json` configuration template. Extract it and run `gomlin --version` and `gomlin-server --version` to check their build IDs. In PowerShell, use `.\gomlin.exe` and `.\gomlin-server.exe`.

| Platform | Contents |
| --- | --- |
| [Linux x64](https://github.com/gomnium/Gomlin/releases/latest/download/gomlin-linux-amd64.tar.gz) | Client and server |
| [macOS Apple Silicon](https://github.com/gomnium/Gomlin/releases/latest/download/gomlin-darwin-arm64.tar.gz) | Client and server |
| [Windows x64](https://github.com/gomnium/Gomlin/releases/latest/download/gomlin-windows-amd64.zip) | Client and server |

## Build

```sh
make verify build
./dist/gomlin-server --check-config --config examples/server.json
```

Use Go 1.27, Git, a C compiler for SQLite and access to the Gomnium module. To connect a server and client, follow the [installation guide](docs/public/getting-started.md).

- [Documentation and topic index](docs/public/guide.md)
- [Configuration and project enrollment](docs/public/reference/configuration.md)
- [Workflow and merge behavior](docs/public/features/issues.md)
- [Development and tests](docs/public/development/testing.md)

Contributors can start with the [engineering records](docs/internal/README.md) and [agent guide](AGENTS.md).
