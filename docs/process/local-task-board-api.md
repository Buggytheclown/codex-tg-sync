# Local task board API contract

Go DTOs live in internal/model/tasks.go. JSON names are snake_case. `internal/tasks.New(store)` returns `*tasks.Service`.

Service methods (context first):
- `ListTasks(ctx) ([]model.Task, error)`
- `GetTask(ctx, id) (*model.Task, error)`; nil means not found
- `CreateTask(ctx, model.CreateTaskInput) (*model.Task, error)`
- `UpdateTask(ctx, id, model.UpdateTaskInput) (*model.Task, error)`
- `MoveTask(ctx, id, model.MoveTaskInput) (*model.Task, error)`
- `SetTaskPolling(ctx, id, model.SetTaskPollingInput) (*model.Task, error)`
- `AddChat(ctx, threadID, title) (*model.Task, error)`; idempotent, starts TODO
- `ListTaskEvents(ctx, id) ([]model.TaskEvent, error)`

Errors `tasks.ErrConflict`, `tasks.ErrInvalid`, `tasks.ErrNotFound` support errors.Is. Mutations require expected_version. Task update replaces editable title/description/source_url/config and may include ordinary waiting settings as described below; sources save their trigger/child definition through the polling operation. Column values: inbox, todo, polling, done. Existing Review cards move to the end of TODO at startup. Polling requires type, once/repeat mode, object config and action type return_task/resume_task/create_task (create_task also needs an owned child_definition). There is no enabled flag; column activates polling. Sources are tasks with create_task action. Execution is an existing ThreadSnapshotState projection, never separately mutated running state. Requests/history are read-only; pending prompt/settings are frozen.

Suggested routes: GET/POST /v1/tasks, GET/PATCH /v1/tasks/{id}, POST /v1/tasks/{id}/move, PUT /v1/tasks/{id}/polling, GET /v1/tasks/{id}/events, POST /v1/tasks/add-chat (thread_id,title). Successful task mutations return full Task. Lists return arrays. Errors use status 409 conflict, 400 invalid, 404 not found. Exact envelope/SSE can be selected by API owner.

Daemon must call MoveTask under its launch mutex, the same mutex spanning claim through definite dispatch. Store cancellation touches pending and starting requests with empty result thread/turn only; an already dispatched or ambiguous request is preserved. Store additionally guards claim/retry of cancelled tasks. Polling runner uses `ListDueTaskPolling(ctx, now, limit)` on Store and `AcceptTaskPollingOutcome(ctx, outcome, approvalTopicID)`; generation captures the due row. Acceptance is atomic with owned child definition copy, cursor, task event and frozen request. No external IO inside the transaction.

## Manual PR processes

`GET /v1/pr-processes` returns the personal process list and the suggested review prompt. `POST /v1/pr-processes` saves one process. Edits and `DELETE /v1/pr-processes/{id}` require its current version. The user opens the editor from the PR header. A custom process needs a menu name, chat name template and first prompt.

The catalog includes computed `execution_defaults` for `custom` and `review`.
Each field has a value and source. An unavailable preview does not block the
list. The optional saved `execution_overrides` object accepts `cwd`,
`model` and `reasoning_effort`. For `cwd` and `model`, an empty or omitted
field in a supplied object means inheritance. An empty `reasoning_effort`
selects inheritance. Omitting that field preserves the saved override for
older clients. Omitting the entire object preserves all overrides on edit.
New launches resolve current defaults and freeze the settings with the request.

`POST /v1/personal-prs/{id}/run-process` takes a saved process ID and version, a client intent UUID, and optionally the previous card ID for an explicit rerun. The response identifies the created or existing card. Acceptance journals a linked TODO task with a frozen prompt, permissions, chat name and launch request. A definite failure can be retried with `POST /v1/pr-process-runs/{task_id}/retry` and its original request ID. Sync admission and uncertain-outcome rules also apply to these launches.

## Approve a launch

`POST /v1/tasks/{id}/approve-launch` accepts `{"request_id":"…"}` and returns
202 when the daemon claims the request. Both the compact card and the full
task report `can_approve` for eligible manual requests. A pending request can
also report `error_summary` when the launch needs attention. Requests for
another card return 404. Stale or ineligible requests return 409. With Telegram
configured, inactive Sync also returns 409. The client refreshes both task
views after the response. A successful claim starts asynchronous dispatch
using the saved settings.
Observe the request state to confirm that Codex started the turn.

## Integration details

Default manual column is TODO. Source event children always start Inbox. A source's `polling.action` is `{type:"create_task", child_definition:{title,description,config,polling?}}`. The definition embeds child settings; no template identity or runtime template routes exist. Definition waiting JSON contains only type/mode/config/action, without runtime cursor/generation/diagnostics. It must be a once return/resume wait; nested create_task actions are rejected. Children copy the definition at event acceptance, retain `source_task_id` as provenance, and do not inherit subsequent edits. Trigger and child settings use one version-checked SetTaskPolling transaction. Source on/off uses the existing move operation.

Child title/description formats take precedence over event labels; supported placeholders use `{{key}}`. Replacement is one pass, and JSON substitution changes string values only. Source/resume prompts equal configured text after one-pass rendering, with no forced context appendix. Polling facts remain in task_events. New child titles are always prefixed with the current source title; cron inserts YYYY-MM-DD HH:mm [Timezone] after the source prefix and before an optional child title. The timestamp is the scheduled occurrence in the configured source timezone, not acceptance time. Legacy scheduled-title filler is omitted.

Composition calls `Service.SetExecutionDefaults(model.TaskExecutionSettings)` with current launch defaults and `Service.SetPollingValidator(func(model.TaskPolling) error)` with the pure typed poller validator. Defaults are copied when task/source child settings are saved; later changes do not change pending requests. Nullable external request `*string` permission fields preserve legacy fallback, while board requests require explicit permissions and obey the source initial launch policy; continuations always require manual Start. The typed validator also validates resolved child waiting settings inside the acceptance transaction; PR source child waits may use {{pr_id}}, {{login}} and {{author}} because those sources supply them. Cron child waits require explicit positive PR IDs and reviewer/author values when applicable; PR-only placeholders are rejected on save/create. Child waits are validated before persistence and again after event resolution.

Moving to Polling validates the runnable action. Resume waiting requires a linked thread and a nonempty continuation prompt. Inactive child waiting can be prepared before its initial request launches. Updates to active settings cannot clear required continuation data. Moving out of Polling, replacing waiting settings, or editing task settings advances generation. Rearming preserves the cursor; replacing PR/login/author/schedule identity resets it. Source definition edits affect future instances only.

`Store.ListDueTaskPolling(ctx, now time.Time, limit int) ([]model.TaskPolling, error)` returns only due tasks in Polling. `Store.AcceptTaskPollingOutcome(ctx, outcome model.TaskPollingOutcome, approvalTopicID int64) (bool, error)` returns false for stale/disabled checks; true includes duplicate-only successful checks. `PollingEvent.Cursor` initializes a created child’s baseline. Error outcomes update attempt/error/scheduling diagnostics only, without advancing cursor or accepting partial events.

`Store.BootstrapTaskSource(ctx, model.TaskSourceImport) (*model.Task, error)` atomically seeds a source with its owned child definition and links legacy request IDs to imported cards and event barriers. Import Key is a durable once-only marker; Column defaults Polling and may be TODO for paused imports. LegacyTaskImport carries cycle SourceKey, EventKey, RequestIDs, optional Variables, Polling, Cursor, Title and SourceURL. Adapters select event identities matching their new checker. Existing request prompt/policy/settings stay unchanged. Repeated import preserves local edits. `ListTrackedTaskThreadIDs(ctx) ([]string,error)` supplies the shared snapshot producer's board target set.

Daemon MoveTask runs under the same claim/dispatch mutex. It dismisses pending/starting/definitely failed requests with empty result thread/turn, and expires their callbacks. Started and ambiguous requests remain untouched. Claim/Retry reject board requests in TODO/Done. CompleteExternalLaunchRequest and receipt-confirmed ResolveExternalLaunchOutcome bind task.thread_id in the same transaction as the request result, enforce the target thread, and preserve the card column. Durable Sync receipts now retain their confirmed turn_id for exact initial-request recovery.

Startup upgrades legacy create_task action references by copying the referenced template definition into action.child_definition and removing template_id, in one transaction. It never derives child settings from source.config or rewrites ordinary task configs/requests. Reopening preserves edited owned definitions. Existing source events supply source_task_id provenance. Legacy template storage remains inert; /v1/task-templates routes return 404.

Source polling.action.initial_launch is optional `{mode:"manual"|"trusted_authors"|"auto", authors?:string[]}`. Missing policy is manual. trusted_authors is valid only for PR sources; normalized login matching is case-insensitive and ignores a leading @. Initial authorization uses the actual observed PR author; unknown authors require manual approval. With Telegram configured, a request with a Telegram delivery route must be visible there before automatic claim. Standalone automatic claims use the saved policy and request state. This policy is distinct from execution.approvals_reviewer and is saved atomically with the source trigger/child definition. It affects new requests only. Ordinary/child waiting actions reject initial_launch, and request validation rejects automatic continuations.

Task.source_author is read-only provenance, populated when a source event creates the task. Initial cards store the source name in request Source and actual author in Sender; continuations prefer the current snapshot author, then persisted source_author, and resolve Source through source_task_id. Source identity linkage is independent of these human display labels.

Bootstrap has a once-only source launch upgrade marker per imported source. It renames exact default Assigned PRs on the arcanum_review source to PR review and fills a missing review launch policy from configured legacy trusted authors. Explicit policy and custom names are preserved. Feedback/existing cron policy and all frozen requests remain untouched; new cron imports retain configured launch_policy. Later configuration edits do not replace UI settings. The upgrade can backfill author from accepted event facts/actual legacy PR Sender. It does not rename historical child tasks.

## Task ordering and drag moves

`MoveTaskInput` accepts optional `before_task_id`. A nonempty ID inserts immediately before that card in the target column; an empty string appends. Omitting the field preserves the older explicit `position` contract. Neighbor insertion validates the moved card's expected version and the anchor's current column and card kind (source versus ordinary task). Missing/moved/self anchors return 409; incompatible card kinds return 400. Cross-column Polling readiness and the launch cancellation gate still apply.

Within a column, order is `(position, id)`. Neighbor insertion atomically rebalances destination positions to spaced integers, including legacy equal positions. Other cards keep their relative order, editable versions, settings, polling generation and requests. Same-column reorder increments only the moved task's version and records a `reordered` event; it does not revalidate/rearm polling or cancel requests in TODO/Done.

The browser previews insertion at card midpoints with a dashed placeholder of the grabbed card's height. The original is dimmed and marked Moving. Drop updates the visible order immediately and shows Saving position until the returned Task settles the move. SSE/focus/periodic refreshes are deferred during dragging or saving; old in-flight snapshots are discarded, then reconciliation resumes. Failures restore the previous order, retain an actionable error and refetch. Drag end and Escape remove the preview; Escape also rejects a later native drop from that gesture. Saving does not await the full-board GET.

## Compact board reads and reorder-only command

`GET /v1/task-cards` returns `TaskCardDTO[]` (empty list is `[]`). It contains task identity, display text, column/position/version and provenance; execution has only last_seen_turn_status/last_seen_thread_status/last_poll_at; requests have only id/status; polling has type/mode/action.type, check timestamps/error and `problem` (empty means configured readiness passed). Config, prompts, child definitions, cursor, execution settings and full snapshots are omitted. `GET /v1/tasks/{id}` remains the full detail read; the legacy task list remains compatible. SSE reconciliation hashes compact cards.

`POST /v1/tasks/{id}/reorder` uses expected_version, column and before_task_id (empty appends) and returns a compact card. The current column must equal the requested column inside the same transaction; otherwise 409, with no changes. The version check and neighbor/category validation apply as for MoveTask. This command does not run polling readiness checks, rearm polling, cancel requests or acquire the Sync/launch gates. The browser uses it for same-column drag; cross-column transfers use `/move` and preserve their launch cancellation guard.

## Priority and attaching existing chats

Task and TaskCardDTO include `priority`: low, normal or high. Create may omit it (normal). Task PATCH may omit it (preserve existing) or provide a valid value; empty/unknown values are invalid. Priority does not reorder cards. Fresh and upgraded tasks default to normal, including newly generated source children.

`POST /v1/tasks/{id}/chat` takes `{expected_version, thread_id}` and returns the same full Task. A positive version is required. Missing task returns404; sources/empty IDs are invalid; stale version, another task owning the chat, active/uncertain launch or conflicting recovered history on an initial attachment return409. Same binding is idempotent at the current version. An explicit replacement reads both previous and target chat authority without resume/start; an active, waiting or nonterminal previous turn prevents replacement. Missing/wrong/failing authority reads reject without a database mutation. Terminal historical requests retain their frozen thread/turn identities; future continuations use the newly bound chat. Link increments task version and polling generation, preserves config/column/cursor, records chat_linked with previous_thread_id and activates the target snapshot projection. No browser launch/approval operation is added.

`POST /v1/tasks/{id}/priority` takes `{expected_version, priority}` and returns a compact TaskCardDTO. A positive version and low/normal/high priority are required (400); a missing task returns404 and a stale version returns409. The transaction updates only priority, version and updated_at and records priority_changed. Ordering, configuration, polling generation/cursor/timestamps and launch requests remain unchanged. The command never enters Sync or launch gates. This lets a card change priority without loading full task details.

Task and TaskCardDTO include ticket_url (empty means unlinked). Create defaults to empty; optional task PATCH preserves the current value when omitted. `POST /v1/tasks/{id}/ticket` accepts `{expected_version, ticket_url}` and returns a compact TaskCardDTO. Positive version and an empty string, tracker key or absolute HTTP(S) URL without credentials are required (400); omitted/null ticket_url is rejected rather than clearing the link. Missing task returns404 and stale version returns409. The command changes only ticket_url, version and updated_at and records ticket_link_changed; it preserves source_url, chat binding, order, settings, polling runtime and launch requests. URLs are stored/displayed only; no external tracker API is called.

A short tracker key (for example TASK-123) is stored as its full HTTPS URL on st.yandex-team.ru by create, optional task PATCH and POST ticket. Ticket_url remains a full URL in full/compact responses. Empty still clears; a missing or null command field is still invalid.

## Configured PR identity and merge completion

Arcanum login is resolved from the daemon configuration for validation and polling; board callers do not need to provide it. Saved legacy login values cannot override the configured account. Missing required configured identity produces a configuration error. This also applies to source-owned child waits.

PR wait config accepts optional boolean complete_on_merge. Explicit false disables completion. If omitted, generated PR review/feedback waits default to true by durable source provenance, while manual/cron waits default to false. PR source child waiting defaults to true; cron child waiting defaults to false. Full detail reads return effective values without changing persisted task versions. The flag is separate from conditions: merged completion stops polling and moves to Done without a continuation event or launch. Closed without merge does not complete.

## Atomic ordinary workflow settings

`PATCH /v1/tasks/{id}` accepts optional `polling: TaskPolling` alongside the existing editable task fields. Omitted or null polling preserves the stored waiting settings; it is not a deletion command. Provided polling is restricted to ordinary tasks and cannot have a create_task action. Sources continue to save their trigger and owned child definition through `PUT /polling`.

Task fields and provided polling share one version-checked transaction. Typed polling validation and active-column readiness use the resulting action and continuation prompt, so switching an active resume wait to return_task can clear the prompt in the same command. Invalid/stale commands or persistence failures roll back both. Inactive settings may be prepared without a chat or continuation prompt; moving to Polling still requires runnable readiness.

The task version and polling generation each advance once. Runtime fields are server-owned: a supplied cursor or timestamps cannot replace observation state. Same-identity saves retain the accepted cursor; identity changes reset it. Provided polling resets scheduling/health fields as the existing polling command does. Existing clients omitting polling retain the existing task-edit generation fence and runtime preservation. Frozen requests and task column/chat identity are unchanged. The browser saves settings first and explicitly activates through the existing guarded move command.

## Failed merge checks

`pr_changes_source` config accepts optional boolean `check_merge_failures`
(default false). `pr_wait` config independently accepts `merge_checks_failed` in
its `conditions` array. The source flag is rejected on other polling types.
Read-only event payloads include the published diff ID and failed checks with
`key: {system, type}`, required/status, optional description and URI. Existing
JSON cursors persist observation/dedup state; no route or database migration is
required. Existing source child-copy, version/generation and launch rules apply.

## Independent rule sets (supersedes single-wait editor behavior)

New ordinary configurations use `type: "rules"`, `mode: "once"`, neutral
`action: {type:"return_task"}` and `config: {rules:[...]}`. Each rule has a stable
`id`, optional `title`, `type: "pr_wait" | "cron"`, source `config`, and `action`.
PR config accepts `condition_groups: [["request_changes"], ["merge_checks_failed"]]`
for OR, or `[["request_changes","merge_checks_failed"]]` for AND. Available terms
also include new_commit, all_answered, all_resolved and pr_merged.
On each complete comments read, `all_answered` checks every published comment by
the configured Arcanum reviewer, including plain comments and follow-ups added
during the wait. Each needs a published reply from someone else in its subtree
or, for a follow-up, a later reply to the same parent. An empty set never matches.
Earlier answers still count when combined with a new commit. A standalone
answer condition requires at least one previously unconsumed reply.
`all_resolved` retains the issues captured when the wait was armed.
Cron leaves use the existing supported schedule,
timezone and maximum lateness, with one scheduled-time event.

Actions are `{type:"return_task",column:"inbox"|"done"}` or
`{type:"resume_task",column:"todo",prompt:"...",auto_start:false|true}`. Prompt rules
need an attached chat and nonempty rule prompt to activate; inactive drafts can be
saved first. A source child template requires nonempty continuation rule prompts.
Explicit status change is mandatory. Any accepted rule stops the entire task's
polling; Done wins among simultaneous due matches, otherwise list order wins.
The runner's outcome carries RuleID and storage resolves that ID from the fenced
stored configuration, never an externally supplied action.

Source feedback config supports the same condition_groups for request_changes and
merge_checks_failed, superseding the editor's boolean merge-failure option. Source
action initial_launch also accepts `none`; action.column selects the new child's
column (omission preserves legacy Inbox). Prompt choices in the source editor move
new children to TODO. The source stays active; copied child rules stay inactive.

Legacy configs and routes remain supported. On editor save the old wait is lifted
into the rule list with its accepted cursor, and complete_on_merge becomes a
separate pr_merged → Done rule. No bulk rewrite, version change on read or frozen
request migration occurs. Automatic continuations retain the original-thread,
frozen-permission, visible-Telegram-card and no-replay dispatch guarantees.

## Task / PR / Schedule identity and explicit PR links

Working cards have stable type `task`, `pr` or `schedule`. Sources have an
empty card type. PR Sources create PR cards and cron creates Schedule cards.
A canonical PR card keeps its unique, required `arcanum_pr_id`. Task and
Schedule cards can have an optional `linked_pr_id` without uniqueness across
cards. This association is independent of `ticket_url`, `source_url`, the
linked chat, and polling configuration.

`POST /v1/tasks/{id}/pr-link` accepts `{expected_version,pr}` for Task and
Schedule. The required `pr` string accepts an ID, an Arcanum URL, or an empty
string to clear. The response is a compact card. The command checks the version
and writes the link and history in one transaction. Existing PR-identity
changes continue through PATCH under the fixed Source identity and pending/idle
chat safeguards. Parent links no longer participate in the API or grouping.

`GET /v1/personal-prs` returns open Outgoing and Assigned lists and linked PRs
with active cards outside those lists. The optional `collapsed` comma-separated
list checks up to 128 local PR IDs against the cached terminal ledger for
preference cleanup. It never requests external data. A positive Merged removes
a stale open row and keeps the linked row only while active cards reference it.

`GET /v1/personal-prs/{id}/move-to-done` lists current card ID, title, column
and version for the confirmed Merged PR. POST to the same route accepts
`{cards:[{id,version}]}`. The daemon rechecks the exact nonempty set in one
SQLite transaction under the launch gate, returns compact archived cards, and
returns 409 when the snapshot no longer matches. The usual Done behavior
applies to pending launches, generations and running chats.

Old schemas require offline `board migrate-card-types --dry-run/--apply` before
normal Store opening. Schema rebuild, legacy source/Done upgrades, archival
History and direct-link removal share one transaction. Report digest includes
tasks, polling, events and referenced legacy definitions. Apply derives commands
from the current verified data; it executes no SQL supplied in the report.

## Shared Arcanum observations and archive reads

`GET /v1/task-cards` and SSE reconciliation include only non-Done cards.
`GET /v1/task-cards?column=done` explicitly loads the local archive. Other column
filters are rejected. Both compact SQL queries filter before building DTOs.
The legacy `GET /v1/tasks` keeps its full-list contract. Point detail reads can
open a Done deep link without loading the archive.

The Done screen uses `GET /v1/done-archive` with optional `q` and `cursor`.
The response contains `items` and `has_archive`, plus `next_cursor` when another
page exists. Each item has ID, version, title, and any recorded completion
time, ticket URL and effective PR ID. A search filters the whole archive.
The page order is completion time descending, then ID ascending, with unknown
dates last. The cursor resumes after the last item even if it has since moved.
Invalid cursors return 400. The legacy archive request and PR archive snapshot
keep their response shapes.

The UI reads archive pages on open, search, load more and retry. Timer, focus,
SSE and reconnect refresh only active data. Selecting a Done card or retrying
details reads it by ID. A newer active or locally confirmed card version
takes precedence over an older archive row. A conflicting Done move rereads
the selected card and retains the archive search for a retry.

There is no `/v1/board-presence` endpoint or browser lease. One daemon-owned
collector serves PRs linked to active cards, Sources and rules, independent of windows.
Identical search queries share a 30-second cadence. Comments and checks are
read only when needed, in a shared round no more often than every five minutes
per PR. Checks results belong to a published diff, while the limit belongs to
the PR. Exceptional metadata/author get is limited to ten minutes per PR.
Board-only get starts are paced at one every 30 seconds across the daemon.
Pagination pages count separately and CLI retries are disabled. Persistent
`daemon_state` limits survive rearm, reopen and restart. Missing payload after
restart waits for the existing limit.

Search facts update display metadata and wake rules without repeating IO.
Deferred groups keep accepted cursor state; a ready OR branch can act while
another waits or has an error. AND groups require a coherent slow round.
Observation watermarks are per group. Waiting alone changes only the next
schedule, without creating attempt/success timestamps. `/pollers` and aggregate
health use expected observation deadlines and terminal state.

Confirmed Merged is durable by canonical PR ID, including rules with no PR card.
It survives late non-terminal observations and does not age into stale. Done
alone does not imply Merged. Neither Done footers nor confirmed Merged create
network demand. Independent active consumers of the same PR can still read it.
The old `interval_seconds` field remains accepted and preserved; both PR editors
show the actual read-only resource schedule.

### Tracker and chat commands

POST /v1/tracker/lookup accepts ticket and returns key, summary, url.
POST /v1/tasks/{id}/create-chat accepts expected_version and attempt_id and returns
thread_id, state, fresh and an optional error. It creates zero turns. A ready
retry returns the same thread with fresh=false.
GET /v1/tasks/{id}/chat-name returns a pending name for a feedback chat.
POST to that route with an empty JSON object explicitly applies the template.
