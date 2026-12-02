# CLI / API reference

## Terminal commands

| Command | Purpose |
| --- | --- |
| `gomlin` | Open the terminal dashboard. |
| `gomlin --help` | List connection flags and command syntax. |
| `gomlin --version` | Print the client build identity. |
| `gomlin skills` | List the skills available to the connected server. |

Use `--server` and `--token-file` to choose a server and its credential. See [client configuration](configuration.md#dashboard-client-settings) for defaults and [manual workers](../features/workers.md) for batch commands.

## HTTP API

The dashboard uses the same authenticated endpoints available to other clients. The [HTTP API reference](api.md) lists requests for server status, projects, planner sessions, and jobs.
