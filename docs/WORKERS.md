# Session intake and Wiki generation

One kiokud process owns the deployment. Fence the old process before starting a replacement against the same object storage.

## Cutover

1. Stop old clients. Drain the old inbox and jobs with the old server. Stop the server and back up SQLite, the encryption key and object storage together.
2. Run `kiokud -prepare-session-wiki` offline with the deployment's data and storage settings. It refuses pending work, assigns stable source names, updates Wiki links and schedules analysis. Resolve any invalid sources before retrying. Test with an isolated copy first.
3. Start the new server and update the CLI and plugins together. Verify the source links, pending analysis, generation and pull. On rollback stop the server and restore the matching data and binaries together. Never delete existing project content to perform this upgrade.

## Session intake

Claude Code uses SessionStart, UserPromptSubmit and Stop. Codex uses SessionStart and Stop. Only the parent Stop synchronously checks the cursor and sends new text. The selected project determines access for **all** inputs, including earlier conversation and tool output. Use `kioku session disable` before sensitive work. Startup records an unselected session locally. The first `kioku -n ORG/PROJECT session select` includes the first message even after resume or compaction, unless sharing was disabled.

If session state is lost or sharing was explicitly disabled, uploads stay off until the user explicitly authorizes sharing with the selected project and runs `kioku session enable`. This local command requires a disabled session, a selected project and a complete transcript boundary. It retains the sender and project, creates a fresh server cursor and skips all pending history, including the enable request, in both events and context. It also excludes older timestamped records flushed late and child records without a reliable timestamp. The next parent Stop sends eligible records.

Reselecting the same project keeps the upload cursor. Selecting a different project starts a fresh server session on the same account and server. The hook stores the local transcript path alongside selection state. Only events after the last identified record at switch time are eligible, including for context. Unsent history goes to neither project. If the boundary cannot be established the switch fails. Disable sharing immediately if the old destination is wrong. It cannot retract accepted input. Filters for credentials, binaries and self-references are best effort.

For a signed-in member or a project write credential, GET `/api/projects/{org}/{slug}/sessions/{sid}/cursor` returns `last_message_uuid`. POST `.../sessions/{sid}/append` takes gzipped JSON with `base`, `last_message_uuid`, optional speech `context` and new `events`. The server stores an immutable temporary object and commits its reference, cursor, submitter and schedule together. A repeated tail is a no-op. A stale base returns 409. A session is bound to the same project and user. No MCP tool submits content.

The Stop hook allows about 10 seconds, 32 MiB compressed and 256 MiB expanded. Failed sends are silent. A later Stop reads from the last acknowledged ID. A permanently oversized delta blocks subsequent uploads. Missing transcript data, unavailable persisted results and a final turn without a Stop can be lost. There is no local retry queue.

## Scheduling and freshness

The first accepted delta in a new project schedules generation 1 hour later. Each subsequent batch is due 12 hours after its first accepted delta. Further uploads leave the project's deadline unchanged, even if it is overdue. See `next_generate_at` in `kioku status`.

When a manual or automatic run claims its inputs, it consumes the schedule. The first run counts even if extraction fails or publishes no changes. New input received after that point starts the next batch. `kioku generate --wait` starts immediately and pulls on success. `--rewrite` regenerates analysis while preserving sources. Check `kioku status` for pending input and analysis.

1. Pin waiting deltas and group by session. Each extraction gets `JOB.md`, `session.jsonl` and its existing session source, if any. `KIOKU_EXTRACTION_MODEL` defaults to `claude-haiku-4-5`. The agent returns only changed sources. A valid empty archive consumes the input. Source publication and release of those input references commit together. Unreferenced objects are garbage collected separately. Provider cleanup can lag.
2. Session facts use `source-session-{hash}.md`. Documents use `source-{slug}-{hash}.md` with the first 16 hex digits of SHA-256 of their exact URL or local key. Equal update timestamps do not create new pages. A more recent fetch wins, including partial text. Successful sources are immediately readable. Failed sessions wait for a later generation. The server sets the session identity and filename from the pinned input and resolves temporary document links. On provider-file validation failure it can retry once with a sanitized correction within the remaining budget. This counts as one generation. Three failed generations quarantine the session, including later deltas, until a manual generation succeeds. The cursor stays intact. The jobs page and API report failure reasons, counts, quarantine and the current project schedule. A failed extraction does not schedule another generation. The CLI returns nonzero for any extraction failures even when it successfully syncs a published Wiki.
3. Analysis reads the published Wiki, `changed-sources.txt` and `WIKI.md`. It returns index, overview, log and analysis pages. On failure the previous analysis and Views remain visible. Successful extractions need no replay. Automatic generation skips analysis and Views when nothing changed.

Expanded agent inputs are limited to 256 MiB. Output archives have separate 128 MiB compressed and expanded limits. Above 64 MiB of published Wiki, new session intake stops and pending session inputs are discarded. Published pages remain readable. A source tree above the limit requires operator attention.

## Generation runner type

`KIOKU_RUNNER` selects `claudemanaged` or `exec`. When unset, all three of `ANTHROPIC_API_KEY`, `KIOKU_MA_AGENT_ID` and `KIOKU_MA_ENVIRONMENT_ID` enable Managed Agents; partial settings fail startup. With no configured runner, the server can accept inbox items and serve a wiki, but generation fails. There is no deterministic fallback. Exec requires the command below. Unknown names fail startup.

Generation uses the operator's runner configuration. Personal generation keys require self-hosting. Do not change runner type until running attempts and cleanup finish.

Each attempt persists its ID, pinned inbox, phase, budget and deadline before it creates external resources. Managed attempts also persist their provider, transport, and resource IDs. Exec persists its job token identity. Recovery uses the saved provider and attempt metadata.

Extraction, analysis and Views share the requested budget (default $10) in that order. Each settled cost reduces the remaining amount. Unknown cost does not reduce it, so this is not a hard spending cap. Below $0.50 no new stage starts. Unstarted extractions remain pending. Views run oldest first, with ties by ID.

The Wiki and each other View run in separate runner sessions under one project generation job. Each non-Wiki View session receives the complete Wiki and its saved prompt in `VIEW.md`. It returns a gzip-compressed tar archive with `index.html` at the root and optional images and CSS under `assets/`, plus optional `summary.md` and `data.json`. Kioku validates those files before writing the View ZIP.

The Wiki View has reserved slug `wiki` and default title `Wiki`. Owners can edit its title and prompt through the View settings and API. Saving settings does not regenerate the Wiki; the prompt applies when a later generation builds the Wiki runner's input archive. The saved prompt applies only to analysis. POST `/api/projects/{organization}/{project}/views` rejects explicit slug `wiki` with 409 and `view slug is already in use`, even without saved Wiki settings. Omitting the slug with title `Wiki` assigns `view-<hash>`. DELETE of the Wiki View returns 409 and `the wiki view cannot be deleted` after authorization checks.

GET and PATCH responses for the Wiki View derive `status` from the published Wiki: `completed` when a Wiki exists; otherwise `pending`. Only `completed` responses include `generated_at`, using `wiki_updated_at`. `wiki_updated_since_run` is null; `error`, `job_id` and `wiki_snapshot_id` are omitted. The Wiki View outputs `wiki/*.md` and has no bundle. MCP `view_list` includes it first and returns no prompts for any View. `view_read` with `view:"wiki"` returns the tool error `the wiki view has no bundle; read it with wiki_read or wiki_search`. Its Web page shows status, update time and a link to the Wiki body instead of an HTML preview.

Editing any View's title or prompt during generation does not change its generation status or skip publication. Each View uses the settings at its input-archive build time: edits before that point apply to this run, and edits after it apply to the next run. Deleting a View during generation skips it with `View が削除済み`, including when a new View reuses its slug with a different `view_id`. A failed View stops later Views, marking them `skipped` with `前の View が失敗しました`; a skipped View does not stop later Views. A failed View deleted before its result is recorded reports `View が削除済み` and does not stop later Views. Missing or incomplete Wiki and a remaining budget below 50 cents also skip Views. Wiki failure fails the project job and prevents other Views from running. The job's `views` contains only non-Wiki Views; `wiki_status` reports the Wiki stage.

## Prompt configuration

The prompts and MCP descriptions are the files in `prompts/`, embedded in the binary. The server renders them once before constructing runners or accepting HTTP requests. See [the configuration reference](../README.md#生成プロンプトと-mcp-の説明) for variables and model handling.

The default Wiki prompt is UTF-8 text with a leading BOM removed, no frontmatter and no template expansion; strings such as `{{.BaseURL}}` remain literal. It must contain non-whitespace text. An empty body stops startup with `prompts: wiki-agent.default-prompt.md: empty body (line 1)`; a leading `---` stops startup with `prompts: wiki-agent.default-prompt.md: syntax (line 1)`. An owner-saved Wiki prompt always takes precedence over the default.

Startup logs record `file` and `sha256` for all four files, including `wiki-agent.default-prompt.md`, without exposing content. The system prompt uses deployment variables only; per-job variables are confined to the user template. `JOB.md` is not customizable. MCP descriptions and optional `instructions` are served to clients, not to the generation agent; no `listChanged` notification is sent.

Analysis runners receive this fixed paragraph immediately after the rendered system:

> WIKI.md in the input holds the project owner's instructions for organizing this wiki. Follow them when you choose, split and structure pages and wiki/index.md. When they conflict with the rules above, follow the rules above.

File-based runners append their fixed input/output instructions after this paragraph. Exec includes the paragraph in its JSON `prompt`.

MA sessions always receive `agent_with_overrides`: rendered system, model when present, the fixed Go tool list, and empty non-nil `mcp_servers` and `skills`. `KIOKU_MA_AGENT_VERSION` still pins the referenced agent version. The MA system limit is 100,000 Unicode runes, checked at startup after adding the fixed paragraph, including when MA is selected implicitly. Agent resources carry the placeholder documented in README; environment resources must be separate for each deployment. Exec receives the rendered system and user message on stdin.

Existing MA sessions retain their original prompts and input archive, including WIKI.md, across restart. Discovery of an uncertain start resumes that session without creating another one; a new generation uses current prompts. Exec stops on restart. MA session-create 4xx errors log `session create rejected status=... type=...`; 429 remains temporary, while other 4xx fail the attempt. Error conversion retains only the HTTP status and SDK error type, never the provider message or request.

## Job credential and network policy

Managed generation uses only attached files and provider APIs. Kioku uploads the
input archive with an expiry, attaches it to the session, and retrieves the
output after successful completion. New managed attempts do not issue a job
token or attach a vault. The client retrieves source text before submission.

Create the Claude environment from [environments/kioku-wiki.yaml](../environments/kioku-wiki.yaml).
Kioku reads back the policy before starting the session. It requires a cloud
environment with `limited` networking, an empty allowlist, and no MCP or package
manager exceptions. Kioku also clears inherited MCP servers and skills, disables
web fetch and web search, and pins the inspected single-agent version. Manage
the environment per deployment and avoid modifying it while the deployment runs.

Use provider projects or workspaces dedicated to the corresponding trust
boundary before attaching real tenant data. In Anthropic, uploaded files are
workspace-scoped even when their mounted copies are session-scoped.

Exec processes the same submitted text over its authenticated HTTP contract.
The trusted command enforces its own network sandbox.

## Storage selection and recovery

Select `KIOKU_STORAGE=local|s3` (or `--storage`, which takes precedence). The default is local, storing objects in `<KIOKU_DATA>/objects` (`./data/objects` when the data directory is also unset). S3 credentials with local selected are rejected. S3 requires all credentials and writes directly to remote storage without a local content cache or fallback. Existing S3 deployments must explicitly select s3. Changing this setting does not migrate existing objects or catalog bucket mappings. Old cache files are unused.

Queued/running generation jobs live in project storage. Generation has a persisted deadline of one hour, with up to four sessions globally and one running generation per project. The worker starts a run and proceeds to another project; there are no intake workers.

Generation phases are `preparing`, `agent_running`, `output_received`, and `finalizing`. The server validates output on retrieval or upload and stores its hash; finalization pins that output against replacement. Only the reconciler calls `Runner.Inspect`, once per job per pass, and passes its `Status` to finalization, failure handling and cleanup. Passes run every 30 seconds, at worker startup, and on signed MA webhooks or exec exit callbacks. The four states are None, Running, Stopped and Unknown; the zero value is Unknown.

For a missing run handle, `Inspect` searches by job and attempt metadata and saves any recovered handle before continuing. A None result waits until five minutes after preparation, then fails with `session creation did not finish`. A recovered running run continues normally. A file-based run must finish successfully. Kioku then waits up to 90 seconds, bounded by the job deadline, for its session or turn to publish the expected output. Ambiguous or invalid outputs fail the attempt. For the existing HTTP contract, accepted output can be published after the run stops unless it was aborted. Unknown or Running waits until the deadline, then failure handling revokes the token, records `AbortReason` and requests `Stop`. A later pass confirms the stop and records the final cost; unknown cost is omitted (`cost_cents` is absent), not recorded as zero. Persistent inspection or stop failures keep the job running until its token deadline (job deadline plus ten minutes), after which it fails with unknown cost. Unavailable runner type configuration fails a running job at its job deadline and defers cleanup until configuration is restored.

Completed/failed jobs retain a cleanup marker and remain in the hot index until resource cleanup and tar removal finish. A late-discovered running run is stopped before cleanup. Each generation has a new job and attempt ID. Discovery matches both IDs, so a previous generation cannot supply its run or cost. Stop confirmation and publication can take until the next pass (up to 30 seconds).

Project deletion interrupts active sessions, records known usage, revokes credentials and removes temporary archives before deleting job records. If reconciliation has not confirmed stop/cleanup, deletion returns 503 and preserves the data needed to retry. New session input remains separate from the running generation.

Finishing a generation and recording its provider cost use the control/content redo protocol; page writes may already be visible before completion. Hourly maintenance prunes expired sessions, invites and old history, and removes unreferenced inbox bodies. The server validates returned archives and never executes their contents.

## External runner (self-host and development)

The exec runner type starts one trusted command for each generation attempt. Production does not use it. The command runs as the kiokud OS user and can read that user's files and process environment, including server credentials. The command must provide its own sandbox and credential isolation; a separate process is not a sandbox. This repository does not include a runner command.

Set both variables and keep the command's executable path absolute:

```sh
KIOKU_RUNNER=exec
KIOKU_RUNNER_COMMAND='["/usr/local/bin/kioku-gen", "--config", "/etc/kioku-gen.json"]'
```

`KIOKU_RUNNER_COMMAND` is a JSON array of strings passed directly as argv, without a shell. Put the command's provider credentials and settings in a file referenced by an absolute argv path, or in its wrapper script. Do not put credentials in argv. kiokud passes only `PATH` from its own environment, `HOME` set to the attempt's working directory, and `TMPDIR` set to that directory's `tmp` subdirectory. It does not pass LLM keys, `DOCKER_HOST`, or the job token as environment variables.

Startup validates the command array and that argv[0] is executable, the `KIOKU_BASE_URL` origin, and the embedded prompt's model, then creates `<DATA>/exec-runs` with mode 0700. Each attempt uses `<job-id>-<attempt-id>` and its `tmp` subdirectory, also mode 0700. `DATA` is the `--data` directory (default `./data`). A missing or non-executable command prevents kiokud from starting.

### JSON contract v1

The command receives one JSON object on stdin, followed by EOF:

```json
{
  "version": 1,
  "job_id": "j_01",
  "attempt_id": "a1b2c3",
  "input_url": "https://kioku.example/api/projects/acme/platform/jobs/j_01/agent/input",
  "output_url": "https://kioku.example/api/projects/acme/platform/jobs/j_01/agent/output",
  "job_token": "<secret>",
  "model": "claude-opus-5-5",
  "first_message": "job: j_01\nnamespace: acme/platform\ninput: https://...\noutput: https://...\n",
  "prompt": "You maintain a team wiki ...",
  "budget_cents": 1000,
  "deadline": "2026-11-07T12:00:00Z"
}
```

For Wiki generation, `prompt` and `first_message` are rendered from `prompts/wiki-agent.system.md` and `prompts/wiki-agent.user.md`, with the fixed WIKI.md paragraph appended to `prompt`. For non-Wiki View generation those fields describe the View archive contract and point to the saved prompt in `VIEW.md`. The configured Wiki model ID is passed as a hint in `model`. A model map uses only `id`, with a startup warning when other keys are set. The input archive's `JOB.md` contains the job metadata. Fetch the gzip tar input with GET `input_url` and upload the complete gzip tar output with PUT `output_url`, using `Authorization: Bearer <job_token>` and `Kioku-Client-Version: 0.1.0` for both. Kioku validates the archive before publication.

The prompt refers to `$KIOKU_JOB_TOKEN`. The command must make that name usable within its sandbox. Outside development, inject the real value into kiokud-bound headers through a proxy so the model and tool output never see it. Use a separate sandbox for every run, allow outbound access only to kiokud and the required LLM API, and disable package-manager networking, MCP, web fetch and web search. Keep provider keys, object-store credentials and other projects' tokens outside the sandbox. Remove the sandbox and its secrets afterwards.

The command enforces `budget_cents` (USD cents) and `deadline`. The common server limits still apply: a minimum budget of 50 cents, a maximum of $10 per session, four concurrent sessions, and the one-hour deadline. The worker's five-minute startup context does not govern the child's lifetime; the reconciler stops it after the persisted deadline.

Write a result object as stdout's last nonempty line:

```json
{"version":1,"reason":"","cost_cents":137}
```

`cost_cents` is a self-reported integer from 0 through 1,000,000 inclusive. Missing, null, out-of-range or non-integer cost, invalid JSON, or a version other than 1 makes the result invalid. Unknown cost is represented by an absent `cost_cents` in `Job.Run`. `invalid result line` is logged at warning level for exit code 0, and debug otherwise. The run handle contains only the attempt ID, with no host paths.

Exit code 0 with a valid result means a normal stop. A nonzero exit or invalid result means a stopped run with the result's reason, or `agent failed` when no reason was supplied. A signal following `Stop` means `terminated`. Exit zero only when generation is finished. The reconciler publishes already accepted output from any stopped run regardless of its reason; an existing abort reason takes precedence over output.

`reason` must contain no secrets. kiokud keeps at most 512 bytes in `Status.Reason`, which can become `Job.Error` and is visible in the job API. It retains the last nonempty stdout line, up to 1 MiB; an oversized line is invalid. For stderr it keeps only a byte count, logged at debug level. Stderr contents are never retained, logged or copied into the job error.

### Stop, shutdown and restart

Stopping sends SIGTERM to the process group and returns immediately. After ten seconds, a still-running child receives SIGKILL. On SIGTERM the command must remove any external resources it created, such as remote sandboxes or containers, within that grace period. Cleanup kills and waits for the child, then kills the group again even after a successful exit to remove remaining descendants. It removes the attempt's working directory only within the configured exec root. A cleanup timeout remains pending for the next reconciliation.

On normal shutdown, kiokud cancels exit-triggered reconciliation, stops its children, and waits up to fifteen seconds before closing the store. On Linux, the direct child also receives SIGKILL if its creating OS thread dies; this does not cover descendants. A crash may leave descendants, and on other operating systems direct children, running. External resources can survive SIGKILL or a crash. Only one kiokud may own a deployment; fence the old instance before starting another against the same project storage.

Before dequeuing new jobs after restart, the worker runs reconciliation once. The exec runner reports lost attempts as stopped with `exec run lost on restart`; jobs without output fail and lose their job tokens. `output_received` and `finalizing` resume publication from accepted output, with unknown cost omitted. Existing abort reasons always take precedence.

An exec run cannot be rediscovered after restart. Keep the same runner configuration to reconcile it and remove its leftover working directory under the same data directory.

## Catalog backup

kiokud has no backup command. Continuous replication of `catalog.sqlite`, such as Litestream to a separate bucket, is operator work outside this repository. For a one-off copy while the service runs, use `sqlite3 DATA/catalog.sqlite "VACUUM INTO '/new/path/catalog.sqlite'"`.

Credential provisioning and restore drills are operator work outside this repository. Keep the application encryption key and backup recovery credentials separately. If `KIOKU_ENCRYPTION_KEY` is unset, the server creates `DATA/encryption.key` (0600) once and reuses it; this file is not included in SQLite backups and must be backed up and restored separately. An explicit environment key takes precedence and is not copied to disk. Restore SQLite with the same S3 endpoint/access and stored project bucket mapping; the newest project content/checkpoints load from S3, not the older backup. Old working cache files can be discarded. In local-development mode without S3, `DATA/objects/` is the durable content store and must be preserved separately. Account recovery still has the configuration backup's recovery point.

SQLite backups do not restore old wiki page contents. Published source pages and any independent object-store backup policy are separate. There is no cross-project content snapshot or page-history restore promise.
