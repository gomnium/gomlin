# Configuration and enrollment

Gomlin reads three JSON files. The account and the location determine which setting takes effect.

| File | Who reads it | Where it belongs |
| --- | --- | --- |
| `server.json` | `gomlin-server`, as the service account | `gomlin/server.json` under the OS user configuration directory. An explicit `--config` selects another file. |
| `.gomlin.json` | The server, through the configured account | At the root of each participating repository on **its default branch**. The leading dot is part of the filename. |
| `client.json` | `gomlin`, as the dashboard user | Optional `gomlin/client.json` under the OS user configuration directory. |

The configuration directory is `$XDG_CONFIG_HOME` (default `~/.config`) on Linux, `~/Library/Application Support` on macOS, and `%APPDATA%` on Windows. The client also reads its earlier `gomlin-v2/client.json` under `$XDG_CONFIG_HOME` or `~/.config` when its current file is absent. On Windows, store tokens and server state in directories whose inherited access permissions restrict access to the intended account and administrators. Use a local disk for the SQLite state database.

The source tree includes `examples/server.json`, `examples/project.gomlin.json` and `examples/client.json`. The `examples/server.vm-ai.json` configuration uses the shared skills repository and task-specific planner and recovery instructions. Check its repository paths and permissions before using it.

## Planner and lead

In the VM example, John interviews the operator with `grill-me`. **Ctrl+G** requests a ticket proposal in a fresh session using `to-tickets` and the conversation transcript. Queueing the approved proposal starts the project's developer, reviewer and CI stages. John also handles bounded repair decisions. The example gives him the server's routing instructions for that task. To add a routing skill, replace the empty `choose_repair_role` array with its discovered ID. For example, `"choose_repair_role": ["shared/team-lead"]` selects `team-lead/SKILL.md` at the root of that repository.

If CI fails, the lead receives the failure, previous feedback, issue title and eligible stages. It returns a role and a reason. A missing or running pipeline stays in the CI wait. A terminal failure enters bounded repair. Omitting the lead routes a repair to the first developer. Exhausting `repair_limit` blocks the ticket for operator input. A disabled runner can leave a pipeline pending. The server has no runner-health API or separate infrastructure-repair skill event.

## Server settings

Server JSON is limited to 1 MiB. Paths described as absolute must be written out in JSON, for example `/home/aiagent/...`. Use the paths owned by the account that starts the server.

| Field | Value and effect |
| --- | --- |
| `listen` | Required loopback host and port, e.g. `127.0.0.1:8791`. A fixed port enables automatic local client discovery. Expose a remote API through an HTTPS proxy. |
| `state_dir` | Required absolute directory for persistent server data, including `runs.db`, ticket checkouts, planning workspaces and publication records. The VM example uses `/home/aiagent/.local/state/gomlin-v2`. |
| `api_token_file` | Required absolute path to the server's operator token. At startup it must contain one nonempty line of at least 32 bytes after trimming. Dashboard clients authenticate with this token. |
| `gitlab` | Original single-account GitLab configuration. Keep it when adding accounts to an existing installation. |
| `gitlab.url` | HTTPS base URL with a host and no embedded credentials. On the VM, `https://gitlab.infra.lab.willdoitlater.com`. |
| `gitlab.group` | Namespace path to search, e.g. `gomnium`. Discovery considers nonarchived member projects under this path, including subgroups, with a default branch and an enabled enrollment file. |
| `gitlab.token_file` | Required absolute path to a single-line GitLab bot token. Used for GitLab API calls and matching HTTPS ticket-repository operations. Skill fetches use the service account's Git credentials separately. |
| `accounts` | Named GitLab group or GitHub organization connections. Configure at least one connection using `gitlab` or `accounts`. |
| `poll_seconds` | Positive integer. Interval in seconds between server scans. The VM uses `15`. |
| `max_tickets` | Positive integer. Maximum tickets holding capacity across the server. A ticket waiting for an operator or login keeps its reservation. |
| `max_runners` | Positive integer. Maximum concurrent execution slots across the server. Admission reserves one slot per active ticket, so the smaller ticket or runner limit also caps admission. |
| `profiles` | Object mapping profile names such as `codex` to ACP adapter settings. Roles select a profile by name through `agent`. |
| `skills` | Object mapping operator-chosen skill names to sources. A role can reference any registered name. |
| `policy` | Default planner, failure handling, execution stages and per-project limits. Enrolled projects can override the fields described below. |

### Connecting more accounts

Keep your existing `gitlab` block and add this top-level field to `server.json`. A new installation can use `accounts` alone.

```json
{
  "accounts": {
    "gomnium-public": {
      "provider": "github",
      "group": "Gomnium",
      "token_file": "/home/aiagent/.config/gomlin/github-gomnium.token"
    },
    "second-lab": {
      "provider": "gitlab",
      "url": "https://gitlab.example.org",
      "group": "engineering/platform",
      "token_file": "/home/aiagent/.config/gomlin/gitlab-platform.token"
    }
  }
}
```

Add an entry per group or organization. Multiple accounts may share an instance when their namespaces are disjoint. GitHub defaults to `https://github.com`. For GitHub Enterprise Server set `url` to the HTTPS instance origin. Use a bot user's token with repository access for the selected organization. The workflow needs Contents, Issues and Pull requests write access, plus access to read checks and commit statuses when CI is enabled. Organization rules and branch protection still apply.

Restart the server after changing connections. Each scan reads the default branch and enrolls repositories with an enabled `.gomlin.json`. GitHub discovery selects writable organization repositories. GitLab discovery includes eligible subgroups. The dashboard project picker shows the account name and repository path, both searchable. A failed account scan surfaces in server status while healthy accounts continue. Live token rotation should retain the same bot identity for publication recovery.

When first upgrading an existing state directory, retain the original `gitlab` block so its project IDs keep their history. Back up `forge-instances.json` with `runs.db`, checkouts and publication journals.

### Developer access

The server can give each developer profile access for the duration of one ticket turn. Configure these entries in `server.json`. Restart Gomlin after changing them.

| Field | Meaning |
| --- | --- |
| `developer_access.<profile>` | Optional policy for developers using this server's named ACP adapter. Omitting it uses the existing developer mode. |
| `network` | Boolean, default false. Enable outbound internet and workspace writes for developer turns through this Codex ACP profile. Gomlin supplies the permissions at launch. |
| `read_issues` | Boolean, default false. The developer can GET `$GOMLIN_ISSUES_URL/<issue-number>` for a live issue in the admitted project. |
| `git_mirrors` | Optional list of private Git dependencies the server bot can fetch for a developer. |
| `git_mirrors[].source` | Canonical HTTPS clone URL without a trailing `.git`, e.g. `https://github.com/gomnium/gomnium`. The developer session receives a temporary Git URL rewrite. |
| `git_mirrors[].account` | Named account owning this dependency. Omit for the original `gitlab` connection. Only tickets enrolled through that account receive the mirror. |
| `git_mirrors[].project` | Namespace and repository path inside the configured group, e.g. `gomnium/gomnium`. The bot needs repository read access. Only Git fetch is exposed. |

For public dependencies, `{"developer_access":{"codex":{"network":true}}}` is sufficient. Public downloads connect directly. To use the existing GitLab bot for private reads, add `read_issues` or explicit `git_mirrors` under the same profile. Both require `network: true`. These settings belong in the server config. The project chooses among server-defined profiles through its role policy.

When Go is installed, the session receives a build and module cache under `<state_dir>/build-cache/<project-id>/`. Gomlin derives private Go module prefixes from the configured mirror sources and sets them in the session environment. The active checkout, toolchain and system certificates are available inside the sandbox. The server keeps the bot credential and publishes developer changes.

### Agent profiles and costs

Each row is relative to `profiles.<profile>`. A profile name is a nonempty key chosen by the operator.

| Field | Value and effect |
| --- | --- |
| `provider` | Required nonempty provider ID. `openai` and `anthropic` select account-login validation over ACP and role-specific session modes. Other ACP adapters can use a provider ID such as `local`. |
| `command` | Required nonempty array of strings. First item is the executable, followed by its arguments. Use separate items for Node and the adapter script when launching through Node. The server runs it as the service account. |
| `context_warning_tokens` | Nonnegative integer. A valid ACP context reading above this threshold raises a dashboard warning. Omitted or `0` disables the warning. It does not stop the run. |
| `rates` | Optional map keyed by the configured role's model ID. Overrides the standard OpenAI or Anthropic model prices for estimates when ACP supplies a token breakdown. An ACP-reported cost, including zero, takes precedence. |
| `rates.<model>.currency` | Required nonempty currency for that rate entry, e.g. `USD`. Totals are grouped by currency. |
| `rates.<model>.input` | Nonnegative price per million input tokens, in that currency. Omission decodes as zero. |
| `rates.<model>.output` | Nonnegative price per million output tokens. Omission decodes as zero. |
| `rates.<model>.cached_input` | Optional nonnegative price per million cached input tokens. Without it, the normal input rate applies. |

### Shared and local skills

| Server field | Meaning |
| --- | --- |
| `skills.<id>.path` | An absolute file or directory containing `SKILL.md`. For a single explicit Git skill, use a repository-relative path. |
| `skills.<id>.repository` and `ref` | Optional single-file Git source. Set both the Git fetch URL and a branch, tag or commit. |
| `skill_sources.<alias>.repository` | Git fetch URL for a whole skill repository. Its access belongs to the server account. |
| `skill_sources.<alias>.ref` | Required branch, tag or commit. Branches refresh during scans. Pin a commit for reproducible selection. |

A regular file at `development/smoke-test/SKILL.md` in source `shared` is selectable as `shared/development/smoke-test`. Add a folder and commit it to `main` to publish another skill. Only the selected skills enter model prompts. A source can contain nested folders, each with its own `SKILL.md`. Repository-root files, symlinks and submodules are skipped. The limit per instruction file is 256 KiB and the source text limit is 32 MiB. Duplicate IDs are errors. Git objects are cached under `state_dir/skill-sources/`. Explicit legacy `skills` remain available.

From `lab@vm-ai`, check repository access and list the actual IDs using the server account. The second command shows the running server's shared and explicit catalog.

```bash
sudo -iu aiagent /usr/local/bin/gomlin-server --check-skills
sudo -iu aiagent /usr/local/bin/gomlin skills
```

### Manual worker tasks

| Server field | Meaning |
| --- | --- |
| `worker_tasks.<name>.workflow` | Ordered, nonempty list of `worker` roles. The name also serves as the task ID in `skills_by_task`. |
| `worker_tasks.<name>.instruction` | Task and expected output for each worker turn. Each stage receives the item, operator input and preceding stage's output. |
| `worker_tasks.<name>.connector` | Optional argument array. Supply an absolute executable followed by its arguments. Gomlin appends `next` or `apply`. Omitting this field runs one text task and saves its result. |
| `worker_tasks.<name>.batch_size` | Items per manual invocation with a connector. The default is 10 and the maximum is 100. |

See [manual workers and Paperless](../features/workers.md) for the command, connector contract and restart behavior.

### Default project policy

Each row is relative to `policy` in `server.json`. With server limits of 2 and project limits of 1, Gomlin can run one ticket in each of two projects concurrently.

| Field | Value and effect |
| --- | --- |
| `planner` | Required role name for the interactive new-ticket and draft session. The role must have `kind: planner`. |
| `lead` | Optional role name for bounded failure routing. It can name the planner or a separately configured role like `john`. Leave out or use an empty string for direct developer routing. |
| `workflow` | Required, nonempty ordered array of role names and optionally `ci`. The VM uses `["developer", "reviewer", "ci"]`. Listing the planner here would add an execution stage after ticket admission. |
| `roles` | Map of role names to definitions. Names are chosen by the operator. `ci` is reserved for the built-in stage. |
| `verify_command` | Shell command run by `/bin/sh -c` in the ticket checkout to verify a candidate commit. May be supplied per project. Each project running coding tickets needs an effective command. A failure or a command that leaves changes in the checkout fails verification. |
| `target_branch` | Default target branch for the normal ticket MR. When the effective value is empty, Gomlin uses the repository's default branch. Split tickets first target their parent's integration branch. |
| `max_tickets` | Required positive integer. Per-project limit for tickets holding capacity. The global server cap also applies. |
| `max_runners` | Required positive integer. Per-project limit for runner slots. The global runner cap also applies. |
| `repair_limit` | Required nonnegative integer. Maximum automatic repair reroutes per ticket before operator intervention. `0` blocks on the first eligible failure. `2` allows two reroutes after the initial attempt. It sets no limit on model turns or tokens within a stage. |

**Role fields** live under `policy.roles.<role>`.

| Field | Value and effect |
| --- | --- |
| `kind` | Required nonempty role behavior. `planner` qualifies for interactive planning. A `developer` can edit the checkout and triggers MR publication. A `reviewer` examines the change. Nondeveloper roles use read-only or planning modes with the built-in OpenAI and Anthropic profiles. A lead can reuse `kind: planner`. A `worker` runs manual tasks in an isolated directory. Its configured connector performs external writes. |
| `skills_by_task` | Map from task ID to a replacement ordered list. Omission inherits ordinary `skills`. An explicit empty list binds zero skills. Built-in task IDs are `clarify_ticket`, `draft_tickets` and `choose_repair_role`. Worker roles also accept registered `worker_tasks` names. Ordinary issue stages take the role’s default list. |
| `agent` | Required profile name from the server's `profiles` map. Multiple roles can select the same profile. |
| `model` | Optional ACP model ID. Omitted, empty or `default` leaves selection to the adapter. A specific value must be supported by that adapter. |
| `reasoning_effort` | Optional ACP thought-level setting. Use a value advertised by the adapter. Omitted, empty or `default` keeps its default. |
| `skills` | Ordered list of registered skill names. Omitted or empty supplies no role skill text. Each selected skill is included in full. The task-specific planning, workflow or recovery prompt is then added by the server. |

## Project enrollment and overrides

Commit `.gomlin.json` to the default branch of each project that Gomlin should work on. Gomlin can fetch a skills-only repository without enrolling it. This example enrolls a project with a `make verify` target.

```json
{
  "version": 1,
  "enabled": true,
  "verify_command": "make verify"
}
```

Omitted overrides inherit server policy. A supplied array replaces the inherited list. Unknown project keys, unsupported versions and trailing JSON are rejected.

| Field in `.gomlin.json` | Value and effect |
| --- | --- |
| `version` | Required integer. Versions `1` and `2` are supported. Use `2` for project skill declarations, task bindings or worker workflow overrides. This is independent of the Gomlin release version. |
| `enabled` | Required Boolean. `true` enrolls the project. `false` disables enrollment. |
| `planner` | Overrides `policy.planner` for this repository's interactive ticket creation. Must resolve to a role of kind `planner`. |
| `lead` | Overrides `policy.lead` for this project. `""` disables an inherited lead and restores direct developer routing. |
| `workflow` | Replaces the full ordered list. In version 2, use `[]` with a `worker_tasks` override to enroll a manual-only project. This disables new tickets and their verification requirement. |
| `role_overrides` | Map keyed by role name. Only the specified role fields change. A new role name may be introduced if the resulting definition passes validation. |
| `role_overrides.<role>.kind` | Sets the role's behavior for this project, such as `developer` or `reviewer`. |
| `role_overrides.<role>.agent` | Selects another centrally defined ACP profile for this role. |
| `role_overrides.<role>.model` | Selects the model ID for this role. An empty value clears an inherited explicit choice. |
| `role_overrides.<role>.reasoning_effort` | Overrides this role's ACP thought level. Empty clears the inherited selection. |
| `role_overrides.<role>.skills` | Replaces this role's entire ordered skill list. Use `[]` to clear it. References can select shared, explicit or project-local skills. |
| `skills.<id>.path` | Version 2. A repository-relative `folder/SKILL.md` read from the same commit as enrollment, up to 64 KiB. An explicit alias cannot shadow a server skill. Alternatively reference `project/foo` directly to select `.skills/foo/SKILL.md`. |
| `role_overrides.<role>.skills_by_task` | Version 2. Overrides individual task keys. Each supplied list replaces the inherited binding. Other keys retain their server values. |
| `worker_tasks.<name>.workflow` | Version 2. Replaces the role sequence for a server-declared manual task when invoked with that project ID. Define new worker roles under `role_overrides`. The server owns the executable and its credentials. |
| `verify_command` | Overrides the checkout verification command. Supply it when the server has no default. Enroll repositories whose commands the service account is trusted to run. |
| `target_branch` | Overrides the normal MR target. Set `""` to use the repository's default branch. |
| `max_tickets` | Overrides the positive per-project ticket cap. Server capacity still applies. |
| `max_runners` | Overrides the positive per-project runner cap. Server capacity still applies. |
| `repair_limit` | Overrides this project's automatic repair budget. `0` disables automatic repairs. |
| `ready_label` | Optional. If set to a nonempty value it must match the provider's ready label, currently `ai-ready`. |
| `conventional_mr_titles` | Accepted Boolean. The current MR creation path always proposes `feat: <ticket title>`. Changing this field has no effect on that behavior. |

## Dashboard client settings

All fields in `client.json` are optional. When the client and server run as the same user, the client can discover the local operator token path and API URL from that user’s server configuration. Each login resolves its own configuration directory. For a remote client, configure its endpoint and a token file readable on that machine.

| Field | Value and effect |
| --- | --- |
| `server` | API base URL. Use HTTPS for a remote endpoint. HTTP is accepted on loopback. |
| `token_file` | Path on the client to the operator token for the selected server. Use an absolute path to avoid dependence on the current directory. |
| `theme` | Optional color overrides. Each supplied value must use `#RRGGBB`. Unknown color names are rejected. |
| `theme.background` | Dashboard background. Default `#14191F`. |
| `theme.primary` | Main text. Default `#D8DCDF`. |
| `theme.accent` | Highlighted labels, selection and borders. Default `#68DCD9`. |
| `theme.muted` | Secondary text and placeholders. Default `#859097`. |
| `theme.footer_background` | Footer and selection background. Default `#68DCD9`. |
| `theme.footer_text` | Footer and selection text. Default `#10262A`. |
| `theme.backdrop` | Dimmed text behind an active dialog. Default `#606970`. |
| `theme.success` | Success status. Default `#008000`. |
| `theme.warning` | Warning status. Default `#FFB454`. |
| `theme.error` | Error status. Default `#FF807B`. |

For the connection, precedence is command-line flags (`--server`, `--token-file`), environment (`GOMLIN_URL`, `GOMLIN_TOKEN_FILE`), client JSON, then local discovery. An endpoint-specific token is used only for its matching endpoint. The client looks for `gomlin/server.json` under the OS user config directory, falling back to `gomlin-v2/server.json` if the first file is absent. The server's own default is `gomlin/server.json`. Set `--config` or `GOMLIN_CLIENT_CONFIG` to choose a client settings file. Existing client files can retain a `layout` entry, which the client ignores.

## Validation and when changes apply

On `vm-ai`, these commands print the actual target of the default configuration path (including a symlink) and check the server JSON as the service user.

```bash
sudo -iu aiagent sh -c 'readlink -f -- "${XDG_CONFIG_HOME:-$HOME/.config}/gomlin/server.json"'
sudo -iu aiagent /usr/local/bin/gomlin-server --check-config
```

To check the candidate file before installing it, run `gomlin-server --check-config --config examples/server.vm-ai.json` from the Gomlin source tree. This validates field values and cross-references. Git access, file contents and adapter login are runtime checks.

The server reloads policy, profiles and limits during scans. Shared branch references follow new commits on the next successful scan. Explicit single-skill entries reload when their source definitions change or the server restarts. Admitted tickets keep their policy, profiles and selected instruction text. Restart the service for listener, state directory, forge connections, operator token or polling interval changes.

For ticket execution and operator actions, see [Issues, branches and verification](../features/issues.md). For adapter sessions and usage reporting, see [Agent sessions and skills](../features/acp.md).
