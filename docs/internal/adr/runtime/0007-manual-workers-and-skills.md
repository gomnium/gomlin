# 0007 · Discover skills and run manual worker tasks

**Status** Accepted. Extends the ACP workspace decision for manually started work.

**Context** Projects share a hierarchically organized skills repository. An operator may also assign agents administrative work with no candidate commit.

**Decision** Resolve server-defined Git sources to commit trees and address skills by source and folder. Let each project select instructions and bind them to explicit server tasks. Keep source text in admitted ticket snapshots. Run manual worker roles in an isolated temporary workspace with a server-owned connector and a durable per-task cursor. Project overrides can change the worker team.

**Rationale** Adding a skill folder requires one repository change. An agent can classify an item while the connector controls the remote record and validates the write.

**Consequences** Connectors must support idempotent application after an uncertain write. A manual job stops at its batch limit or first failure and resumes on explicit invocation. Coding stages retain their Git checkout, candidate verification and manual merge.

[Configuration](../../../public/reference/configuration.md) · [Manual workers](../../../public/features/workers.md)
