# 0002 · Put forge operations behind an issue provider

**Status** Accepted in v2.

**Context** Tickets, comments, branch protection and merge reviews have provider-specific HTTP representations. The workflow needs stable operations across installations.

**Decision** The engine calls `issues.Provider` using Gomlin project, ticket, note and merge-request types. GitLab is the first implementation and the current server wires it at startup. Git checkouts and verification remain on the server.

**Rationale** Keeping HTTP details in the adapter allows another provider to implement the same workflow. Candidate identity and merge destinations remain visible to the engine.

**Consequences** Each implementation must support the operations it advertises and preserve issue identity and unrelated labels. Adding another provider requires an adapter, configuration and startup wiring, Git credentials and contract tests. A future provider without merge requests would need a decision about how to supply that capability.

[Provider contract](../../../public/features/providers.md)
