# Manual workers

A `worker` role runs an ACP turn in a temporary directory. A manual workflow can chain several worker roles. The operator starts it from the normal client. The server owns the job after that and records the result in `state_dir/workers/<project-id>/<task>/journal.json`. Standalone runs use project ID `0`. Manual work uses the same server and project runner limits as ticket execution. A busy server returns a capacity error. Each invocation has a 30-minute deadline and stops on the first failure.

## Try a text task

In `server.json`, add this role under `policy.roles` and the task under the top-level `worker_tasks` map. Use your existing `codex` profile.

```json
{"kind":"worker","agent":"codex","model":"gpt-6.2-sol","skills":[]}
```

Name the role `archivist` and the following task `summarize`.

```json
{"workflow":["archivist"],"instruction":"Summarize the operator's text in one sentence."}
```

```bash
gomlin worker run summarize -input 'The invoice arrived on Tuesday and was paid on Friday.'
gomlin worker status summarize
```

Status reports `running`, `done`, `failed`, `interrupted` or `batch complete`. A text run returns its final role’s output in `result`. Starting another text run processes the new input. No Git checkout, issue, CI pipeline or merge request is created. The existing Gomlin service still uses its configured GitLab connection for startup and ticket discovery.

## Tag Paperless documents

The complete `examples/server.vm-ai.json` includes `archivist` and `tag_documents`. Set the connector’s `--url` to your own Paperless base URL. The example includes an invalid placeholder. The connector reads a Paperless token from its configured file. Use a Paperless account that can read the intended PDFs and tags and edit the documents. The connector sends the PDF's extracted OCR text, title and tag choices to the selected ACP profile. Choose a profile suitable for that document collection.

From the **Gomlin source directory on vm-ai**, as `lab`, install the connector and enter the token once.

```bash
(
  set -eu
  sudo install -d -o aiagent -g "$(id -gn aiagent)" -m 0700 /home/aiagent/.local/share/gomlin /home/aiagent/.config/gomlin
  sudo install -o aiagent -g "$(id -gn aiagent)" -m 0700 examples/workers/paperless_tags.py /home/aiagent/.local/share/gomlin/paperless_tags.py
  sudo -iu aiagent python3 -c 'from getpass import getpass; from pathlib import Path; import os; os.umask(0o077); t=getpass("Paperless API token: ").strip(); assert t, "empty token"; f=Path.home()/".config/gomlin/paperless.token"; f.write_text(t+"\n"); f.chmod(0o600)'
)
```

To supply your own categorization skill, commit it to the shared repository, then assign its discovered ID to `policy.roles.archivist.skills_by_task.tag_documents`. The example runs using the task instruction until you assign a skill.

```bash
sudo -iu aiagent /usr/local/bin/gomlin worker run tag_documents
sudo -iu aiagent /usr/local/bin/gomlin worker status tag_documents
```

Each invocation considers PDFs in increasing Paperless document ID order, stopping after the configured batch size or the end of the collection. It reads existing OCR text and offers existing tag IDs. The connector accepts a JSON object such as `{"add_tags":[4,7]}`, checks the IDs, and uses an additive bulk edit for that one document. An empty list records a successful review without adding tags. Missing OCR or a document above the example's size limit stops the batch at that document. Its ID appears in the error.

Re-run the same command to continue. Gomlin saves the model decision before applying it and advances the cursor after the connector succeeds. An interrupted or uncertain write replays the saved decision. Adding the same tags again preserves other tags. A connector that explicitly rejects a decision before writing lets the next manual run request a new decision. The checkpoint follows increasing document IDs. Editing an already-processed PDF does not automatically reclassify it. Give a different Paperless installation its own task name and checkpoint.

### Project-specific workers

An enrolled project can select different profiles, roles and skills for the same task. Put this in its root `.gomlin.json`. The empty ticket workflow and an explicit worker task enroll a manual-only project. No verification command is required. The example expects `.skills/filing-rules/SKILL.md` on the default branch.

```json
{
  "version": 2,
  "enabled": true,
  "workflow": [],
  "role_overrides": {
    "records-clerk": {
      "kind": "worker",
      "agent": "codex",
      "skills_by_task": {"tag_documents": ["project/filing-rules"]}
    }
  },
  "worker_tasks": {"tag_documents": {"workflow": ["records-clerk"]}}
}
```

Use the actual GitLab project ID for both commands. Gomlin's project in the supplied pipeline logs is `45`.

```bash
gomlin worker run tag_documents -project 45
gomlin worker status tag_documents -project 45
```

### Writing another connector

Use an operator-installed executable. A connector runs as the service account and owns the target service credentials. Each invocation receives one JSON object on stdin. The result goes to stdout. The per-call timeout is one minute and the output limit is 1 MiB.

| Command suffix | Input | Success |
| --- | --- | --- |
| `next` | `{"cursor":""}` initially, then the last acknowledged cursor | Return `{"id":"42","cursor":"42","input":{...}}` or `{}` when there is no more work. Supply a stable ID and a cursor that advances. |
| `apply` | `{"id":"42","cursor":"42","output":"..."}` | Validate the model output, apply it idempotently to the supplied item and exit zero. |

A nonzero exit stops the batch. An optional stdout object `{"error":"short operator-facing message"}` provides a diagnostic. Add `"rejected":true` only when validation failed before any external write. Keep secrets and document text out of diagnostics. Project JSON can select preconfigured roles and skills. Register all connector executables and credential paths in the server configuration.

[Paperless REST API](https://docs.paperless-ngx.com/api/) · [Worker workspace decision](../decisions/runtime/0007-manual-workers-and-skills.md)
