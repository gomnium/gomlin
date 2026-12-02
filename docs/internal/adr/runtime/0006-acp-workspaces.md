# 0006 · Run ACP sessions in server-side Git checkouts

**Status** Accepted in v2.

**Context** Planning depends on the repository's existing behavior. A developer and reviewer also need access to the same candidate files when the operator connects from a different device.

**Decision** Give an interactive planner its own checkout of the project target branch. Run development, review and verification in the server's ticket checkout. Select each agent and its skills through the effective policy. Use ACP to create a session with that working directory.

**Rationale** Both a local and remote client can plan against the actual repository. Restarting a stage can reuse the ticket's files while opening a fresh agent session.

**Consequences** Repository instructions and detailed documentation are available in the checkout. Automatic reading of repository instructions is adapter-specific. Configured role skills are supplied by Gomlin. A change to this boundary affects the server, the ACP integration and the agent documentation.

[Agent sessions and skills](../../../public/features/acp.md)
