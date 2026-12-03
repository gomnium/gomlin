# 0013 · Ship the client and server together on each host platform

**Status** Accepted.

**Context** An operator can host a server on Windows, macOS or Linux and connect from the same machine or from another operating system. A successful Go cross-build alone cannot establish that the packaged server can open its SQLite database or accept a client connection.

**Decision** Publish archives for Windows x64, Linux x64 and macOS on Apple Silicon. Every archive contains the native `gomlin` client and `gomlin-server`. The two programs communicate through the same authenticated HTTP API on every platform.

**Rationale** Operators can download once and decide where to host the server. Platform-specific process and file handling stays on the server side of the API.

**Consequences** Each release target needs a native runner. The packaging check extracts the archive, starts its server, and connects its client before the build can become the latest download. Repository verification commands and ACP adapters must run on the chosen host.

[Install and connect](../../../public/getting-started.md) · [Server lifecycle](../../../../cmd/gomlin-server/) · [Release workflow](../../../../.github/workflows/ci.yml)
