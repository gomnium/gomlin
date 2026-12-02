# 0009 · Select developer permissions through ACP

**Status** Accepted.

**Context** A network-disabled workspace can edit a ticket yet stop when verification needs a dependency. Instructions in the developer prompt cannot grant that access.

**Decision** The server operator can enable developer network access per ACP profile. Gomlin supplies a temporary named profile when the Codex ACP adapter starts its runtime. The normal account login and centrally managed restrictions still apply. Gomlin confirms it via ACP before the first prompt. An optional per-session loopback service exposes live reads for the admitted GitLab project and Git fetches for explicitly configured dependencies. The existing server bot authenticates the upstream requests. The developer receives a short-lived local address. Gomlin owns commits and MR publication.

**Consequences** The adapter enforces workspace and network permissions. Planner, reviewer and manual-worker sessions keep their existing modes. Restarting the server applies access changes to the next developer session, including a resumed ticket. An expired account login and a declined permission retain their existing operator recovery paths.
