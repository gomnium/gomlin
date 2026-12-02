# HTTP API

Send `Authorization: Bearer <operator-token>` on every request. Authenticated API actions return JSON. The TUI polls the API and uses these same actions.

| Method and path | Operation |
| --- | --- |
| GET /v1/status | Server build identity |
| GET /v1/overview | Queue, stages, pending questions, history, runner capacity and per-job usage |
| GET /v1/skills | Sorted explicit and shared server skill IDs |
| POST /v1/workers/{task} | Start one manual batch with `{"project":0,"input":""}`. A disconnected client can check back later. |
| GET /v1/workers/{task}?project=45 | Latest job status, completed count, result or error. Omit the project for server defaults. |
| GET /v1/projects | Enrolled projects |
| GET /v1/projects/{id}/drafts | Open provider drafts |
| POST /v1/projects/{id}/drafts/{draft}/close | Close an open provider draft, retaining its history and labels |
| POST /v1/sessions | Open a planner using `{"project":45,"draft":0}` |
| GET /v1/sessions/{id} | Connection, activity, context, messages and preview |
| POST /v1/sessions/{id}/messages | Send `{"text":"…"}` for clarification. Supply `"task":"draft_tickets"` for a proposal using the discussion so far. |
| POST /v1/sessions/{id}/save | Save `{"action":"draft","text":"…"}` or publish `{"action":"queue"}`. Returns `{"url":"…","issue":79}` with the provider web URL and issue number. The issue number is omitted when unavailable. |
| DELETE /v1/sessions/{id} | Close interactive planner |
| GET /v1/jobs/{id}/activity | Bounded live ACP output for this local job ID, including announced child sessions. An inactive job returns an empty snapshot. Requires the operator token. |
| POST /v1/jobs/{id}/answer | Reply to a pending question with `{"text":"…"}` |
| POST /v1/jobs/{id}/changes | Request a repair with `{"text":"…"}` |
| POST /v1/jobs/{id}/retry-review | Queue a citation-blocked review after confirming the recorded candidate. Send an empty body. |

The optional `can_retry_review` flag identifies a citation-related block that offers the retry action. Overview jobs carry the numeric project ID and, when available, `project_name` and `repair_limit`. The optional `live` object identifies the active ticket role, its activity, Unix start time and last reported event time. Jobs with a provider-confirmed terminal outcome use `merged` or `closed` status. When available, `mr` gives the merge request number and `mr_url` gives its recorded URL.

Entries in `sessions` may include `started_at` (Unix seconds), `duration_ms` and `outcome`. The optional `decision` records the workflow decision produced by that session, and `message` carries the associated decision text when available. Read `outcome` for the error text when the session prompt fails or its workflow decision cannot be decoded. Those errors leave `decision` and `message` empty. A repair session can include `repair_trigger` with the decision or failure that prompted it. Older entries may omit these fields.

In `usage`, `context_used`, `context_size`, `total_tokens` and `cost` are omitted when unavailable and carry a numeric zero when recorded as zero. The token breakdown omits zero-valued fields. Use `has_input`, `has_output`, `has_cache_read` and `has_cache_write` to distinguish a known zero from a missing count for `input`, `output`, `cached_input` and `cached_write`, respectively. Older records can use `has_tokens` to indicate both input and output are available. For the job-level `cost` aggregate, `token_sessions` and `missing_token_sessions` give the coverage of `tokens`. `amounts` groups known costs by currency, and `unpriced_sessions` counts sessions without a cost.

An active job’s activity snapshot may include `context_warning_tokens` from the parent session’s ACP profile. The same threshold applies to all agents in the snapshot. An agent’s optional `context` object contains its latest valid ACP reading, with integer `used` and `size` token counts. A reading with `used: 0` is a measured zero. An omitted `context` means no reading is available.

Run an authenticated status check against your local server or SSH tunnel.

```sh
curl --fail-with-body -H "Authorization: Bearer $(cat "$GOMLIN_TOKEN_FILE")" "$GOMLIN_URL/v1/status"
```

Overview jobs include `issue_url` and `mr_url` when available, including jobs in History. The `issue` and `mr` fields carry the provider reference numbers.

Use the local job ID from the overview for job actions. Project draft routes take the provider project ID and issue number. Session routes take the ID returned by `POST /v1/sessions`. A successful mutation can return JSON `null`. Authentication failures return HTTP 401. Malformed action payloads return 400, and rejected operations such as answering a ticket in the wrong state return 409. When a comment was saved but labeling failed, the error identifies the label to apply to deliver that comment.
