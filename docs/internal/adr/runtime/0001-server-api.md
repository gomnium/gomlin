# 0001 · Run work on the server behind an HTTP API

**Status** Accepted in v2.

**Context** An operator may disconnect the terminal or switch devices while a worker is running. Skills, credentials and checkouts live on the runner host.

**Decision** The server owns SQLite execution state, the scheduler, Git and ACP processes. The TUI uses the authenticated HTTP API for both reads and actions. A local interactive launch can open the TUI once the server starts.

**Rationale** Clients can reconnect to one authoritative job state. Additional clients can implement the same operations without reproducing scheduling or acquiring provider credentials.

**Consequences** A client disconnect leaves jobs running. An interrupted worker restarts its stage against the saved checkout. Interactive planner conversations belong to the running server process. Saving a draft makes the issue available after a restart.

[Architecture](../../../public/architecture.md) · [HTTP API](../../../public/reference/api.md)
