# 0012 · Route projects across forge accounts

**Status** Accepted.

**Context** GitLab and GitHub can assign the same numeric repository ID. Gomlin stores a numeric project key in run records, checkouts, publication journals and client requests. Existing installations have active jobs keyed by GitLab's native ID.

**Decision** Keep each provider's issue and review numbers local to its repository. Assign each forge instance a stable numeric namespace in a registry under the server's state directory. Reserve namespace zero for the original GitLab instance. Accounts on one instance share its namespace and discover disjoint groups. The server routes enrolled project keys to the adapter and credentials that discovered them.

**Rationale** A repository keeps its identity across token rotation, account renaming and configuration reordering. Existing jobs and API consumers can continue to use positive numeric IDs. Native repository IDs use the low 40 bits and the namespace uses up to 13 bits, keeping the result exact in JSON clients.

**Consequences** Back up the registry along with the SQLite database. Changes to account definitions require a restart. Credential files remain server-owned. A scan failure can temporarily remove that account's projects from discovery and routing. Other healthy accounts can continue processing their tickets.

[Provider contract](../../../public/features/providers.md) and [account configuration](../../../public/reference/configuration.md#connecting-more-accounts).
