# codex-tg-sync

`codex-tg-sync` runs a local task board backed by Codex App Server. With Telegram configured, it also mirrors Codex chats into topics in one private forum where the operator can follow status, steer work, answer input, approve commands, stop a turn, and read the final result.

The only supported Telegram surface is Sync mode in that configured forum group. Direct messages, observer commands, and global observer panels are not supported.

The repository is named `codex-tg-sync`; the command-line binary and local data directory keep their existing names: `ctr-go` and `~/.codex-tg`.

## What it does

- Synchronizes Codex Desktop chats into Telegram topics with `/sync on`.
- Starts or steers the correct Codex turn from plain text in its topic.
- Renders compact `[User]`, `[Status]`, `[Approval]`, `[Input]`, and `[Final]` cards. Status edits follow state or commentary/plan changes; clocks and tool counters alone do not cause writes.
- Edits resolved approval/input cards in place and removes their buttons.
- Creates project-backed topic drafts with `/projects` and dated chats with `/newchat`.
- Collects durable launch requests from cron, Yandex Messenger, assigned Arcanum reviews, and feedback on the operator's PRs.
- Shows active launch requests with `/requests` and poller state with `/pollers`.
- Sends short terminal notifications back to configured external sources.
- Keeps Codex App Server local; no public App Server listener is required.
- Stores topic identity, callbacks, launch requests, delivery state, and snapshots in local SQLite.

This fork is currently distributed from source. It does not yet publish GitHub Release binaries.

## Requirements

- Git and Go `1.26` or newer.
- OpenAI Codex CLI, signed in, with `codex app-server` available.
- Node.js and npm to build the local task board.

For Telegram Sync, also prepare the following.

- A Telegram bot token.
- One Telegram numeric user id.
- One private Telegram supergroup with Topics enabled, containing only that user and the bot.
- The bot must be an administrator with topic-management and message-deletion rights.

[Codex App Server](https://developers.openai.com/codex/app-server) is currently experimental. Keep it local; do not expose it directly to the internet.

## Quickstart

### Local board without Telegram

From the cloned repository on macOS or Linux, build the binary and the board.

```sh
go build -o ./ctr-go ./cmd/ctr-go
(cd ui && npm ci && npm run build)
./ctr-go init
```

Leave the Telegram bot token blank in setup. Accept or fill in the Codex settings. Start the daemon from the checkout and open `http://127.0.0.1:8765`.

```sh
export CTR_GO_CONTROL_API_LISTEN=127.0.0.1:8765
export CTR_GO_UI_STATIC_DIR="$PWD/ui/dist"
./ctr-go daemon run
```

For the macOS service, use `./ctr-go service install` and leave the token blank. Set the board address and installed UI path in the service's config as described under [Local task board](#local-task-board). All three Telegram credentials must be present to enable Sync. Remove all three, their legacy aliases and any explicit Telegram topic settings from the config and process environment to switch an existing profile to standalone, then restart.

### Run with Telegram Sync

The commands below are for macOS and Linux. A Windows foreground-run example follows.

### 1. Prepare Telegram

1. Create a bot with [BotFather](https://t.me/BotFather) and save its token.
2. Create a private supergroup and enable Topics.
3. Add only yourself and the bot to the group.
4. Make the bot an administrator with permission to manage topics and delete messages.
5. Record your positive numeric user id and the negative forum group id, which normally starts with `-100`.

### 2. Check Codex

Install and sign in to the [OpenAI Codex CLI](https://developers.openai.com/codex/cli), then verify that App Server is available:

```bash
codex --version
codex app-server --help
```

### 3. Download and build

```bash
git clone https://github.com/Buggytheclown/codex-tg-sync.git
cd codex-tg-sync
go build -buildvcs=false -o ctr-go ./cmd/ctr-go
```

### 4. Configure and run

On macOS, the simplest persistent setup is a user LaunchAgent:

```bash
./ctr-go service install --start --start-at-login
./ctr-go doctor
```

The six-step wizard asks for the bot token, user id, forum group id, default work directory, Codex Chats directory, and Codex binary. It writes `~/.codex-tg/config.env`, installs the LaunchAgent, and starts the daemon. Keep the cloned directory in place because the service points to the built `ctr-go` binary there.

To run in the foreground on macOS or Linux instead, use this path instead of `service install`:

```bash
./ctr-go init
./ctr-go doctor
./ctr-go daemon run
```

On Windows, build and run in PowerShell:

```powershell
git clone https://github.com/Buggytheclown/codex-tg-sync.git
cd codex-tg-sync
go build -buildvcs=false -o ctr-go.exe ./cmd/ctr-go
.\ctr-go.exe init
.\ctr-go.exe doctor
.\ctr-go.exe daemon run
```

### 5. Enable Sync

For the first activation, send these commands in the forum's built-in `General` topic. A successful `/sync on` renames it to `Control`:

```text
/sync on
/status
/projects
```

`/sync on` validates the private two-member forum and connects Codex chats active in the last 24 hours. The initial limit (default five) also controls creation attempts per discovery pass; all fresh chats eventually connect, with no overall count cap. Sync stays on when no chat is fresh. Passive topics expire after 24 hours without activity and return when the chat becomes active again; history stays in Codex. Local unfinished Telegram dispatch stays protected. First catch-up shows the latest prompt, current Status, and completed Final, even when the result predates activation. Send text in a task topic to start or steer its turn; use `/stop` to interrupt it.

Accepted external work starts in Codex independently of Telegram. Launch cards show Codex and Telegram outcomes separately; Telegram Retry restores the same chat without repeating the job.

If topic creation has an unknown outcome, automatic creation pauses. Control and `/status` identify the ambiguous operation. Existing topics continue updating; inspect the operation before manually clearing its creation marker.

Sync preserves its enabled state, session, topics, and messages after a daemon restart. Catch-up runs automatically after Telegram validation and App Server reconnect. Previous writer leases and approval/input buttons expire; prompts are never replayed.

## First Telegram session

The bot clears its default command scope and publishes commands only in the configured forum group. Use `Control` for group-level commands and task topics for plain-text Codex prompts.

## Telegram commands

The visible menu contains exactly:

- `/sync on|off`
- `/status`
- `/pollers`
- `/requests`
- `/refresh`
- `/projects`
- `/newchat`
- `/stop`

`/repair` is accepted in Control but intentionally omitted from the menu. It recreates bridge App Server sessions without deleting Codex threads.

`/projects` lists known local project workspaces. Choosing a project creates a ready topic; the first text message creates the Codex thread and first turn. `/newchat` creates a dated Codex Chat under `CTR_GO_CODEX_CHATS_ROOT`.

Messages, callbacks, and commands outside the configured Sync group are ignored before route or App Server access.

## Permissions and approvals

Telegram-started threads and turns explicitly request:

- approval policy: `on-request`
- approvals reviewer: `auto_review`
- sandbox mode: `workspace-write`

This avoids inheriting a read-only/untrusted App Server default. Codex may still ask for approval. The action card offers one-time approval, command-prefix approval, deny, and cancel. `Allow command prefix` is App Server's `acceptForSession` decision for the proposed prefix; it is not blanket approval for every command in the session.

External launch requests may use explicit execution settings from:

- `CTR_GO_EXTERNAL_REQUEST_APPROVAL_POLICY`
- `CTR_GO_EXTERNAL_REQUEST_APPROVALS_REVIEWER`
- `CTR_GO_EXTERNAL_REQUEST_SANDBOX_MODE`

## Launch requests and pollers

All sources enter the same durable request lifecycle. The Requests topic shows a `[Launch request]` card before a request starts. Use:

- `/requests` for active, non-closed requests and their status.
- `/pollers` for enabled pollers, last attempt/success, consecutive failures, and current activity.

Poller health sends one shared warning after ten minutes of failed checks and
confirms recovery after five minutes of successful checks. After startup or a
sleep gap, the existing four-minute warm-up comes before these timers.

PR and cron sources live in the local task board's SQLite database. Existing cron schedules from `~/.codex-tg/cron.json` are imported once. Edit those schedules and custom sources in the source list.

Open the gear next to **Outgoing** for PR feedback and **Assigned** for PR review. **Create PR card** shows what happens when a PR appears. You can create a card in Polling, create it in TODO and request a launch, or create it in Inbox or Done without a request.

**Card polling** shows the rules copied to new cards. They run while the card is in Polling. Each rule has its own conditions, destination and launch action. Outgoing can use the same fix prompt at discovery and after a polling event. In Assigned, the first Auto launch on discovery or a PR event is limited to trusted authors. A Cron rule uses its own launch mode. Manual requests wait for **Approve** on the board or **Start** in Telegram. A permitted launch uses the linked chat or creates one for the card.

Arcanum polling uses the authenticated `ya tool gena-arcanum-cli` and the board's shared Outgoing and Assigned lists. It creates one PR card per PR. Assigned PRs authored by the configured reviewer are skipped. Previously created cards and requests keep their saved rules and launch decisions.

### Production releases on the board

Set the watched Arcadia CD processes in the daemon config. Each entry selects
one trunk release and the CI stage and jobs that prove its production rollout.
Set the display label in `name`. The optional `timeline_url` links the
assembling release to its Arcanum timeline and supplies a fallback link for
a numbered release when CD does not return a link.
Omit the setting to disable release reads.

```dotenv
CTR_GO_RELEASE_PROCESSES='[{"name":"Example backend","config_path":"services/example/a.yaml","release_id":"backend","prod_stage":"production","prod_jobs":["deploy-production"]}]'
```

The daemon uses the authenticated `ya tool mcp connect cd` with the same
configured `CTR_GO_ARCANUM_YA_BIN` as Arcanum. **Add task** on a PR creates a
linked card. In its Polling settings choose **Production release**, set the
delay in minutes and choose the action. The delay starts with the earliest
qualifying rollout among the configured processes. The task must be in
Polling for the rule to run. A permitted prompt uses the linked Codex chat or
creates one for the card. Merge keeps release tasks out of bulk Done.

Merged PRs with confirmed membership appear under **Releases**. A PR that
appears in several runs keeps one group, with links to other confirmed runs.
After a crash, the launch card offers **Retry** when the SQLite journal proves
the prompt was unsent. An unknown dispatch is reconciled with Codex.

## Local task board

The board has a collapsible source list on the left, Inbox / TODO / Polling / Done in the center, and card details on the right. Running/completed describes the chat pass, independently of the column. Set launch timing and policy in the PR section settings or the appropriate source editor. Use **Approve** on a task row or in its Overview to launch the saved prompt. With Telegram configured, **Start** in Telegram acts on the same request and launches require active Sync. Standalone launches use the local App Server directly. Discussion and result review stay in Codex. New child titles start with the source name. Cron adds the scheduled local date, time and timezone. The default review source is `PR review`. Custom source names and historical task/request titles are preserved.

Cards have stable Task, PR, or Schedule types. In Overview, give any working
card a PR ID or Arcanum URL to group it in that PR's lane. Tracker tickets remain
independent. A confirmed merged PR stays visible while it has active cards.
Use **Move all to Done** to archive the group together, and **Done** in the header to
open the archive. PR status reads outside Polling do not start chats or run
action rules. PR discovery across Sources reuses the canonical PR card.

Databases predating typed cards need the offline card-type migration:

```sh
ctr-go service stop
# Preserve a consistent offline SQLite backup, including any WAL, before applying.
ctr-go board migrate-card-types --dry-run --output migration-report.json
ctr-go board migrate-card-types --apply migration-report.json
ctr-go service start
```

The report contains private card identities; keep it outside the public checkout.
Apply rejects a changed database/report and preserves card/chat IDs, histories,
requests and polling ownership. Legacy Task PR links are archived in History
and cleared from the active field. A previous binary
requires restoration of its pre-migration database backup.

Build and install the frontend from `ui/`:

```sh
npm ci
npm run build
mkdir -p "$HOME/.codex-tg/ui"
cp -R dist/. "$HOME/.codex-tg/ui/"
```

Set `CTR_GO_CONTROL_API_LISTEN` to a loopback address such as `127.0.0.1:8765`, and `CTR_GO_UI_STATIC_DIR` to the expanded absolute path of `$HOME/.codex-tg/ui` in the daemon's configuration. Restart the daemon and open that address. Keep installed assets in the daemon's application directory: macOS privacy restrictions can prevent a launchd service from reading a checkout under Documents even when API requests work. The static path must not depend on the service's working directory.

After each production UI update, rebuild and copy `dist/.` into the configured static directory again, then refresh the browser. Building alone does not update the installed UI. See [UI run instructions](ui/README.md) for validation and development.

Each source owns the task it creates: title, initial/continuation prompts, CWD, execution settings and optional child wait. Edit these alongside the source trigger in one panel. Source edits affect future tasks; existing tasks and pending requests keep their copied settings. Moving to TODO/Done cancels unstarted requests; it does not interrupt an active turn. A busy chat requires another explicit Start after it completes. The explicit [codex-task skill](skills/codex-task/SKILL.md) adds the current or linked chat to TODO without starting it.

Cron deduplication identifies the scheduled date and time, so moving today's schedule from 13:00 to 16:00 permits a new occurrence while polling is active. Rechecks and daemon restarts do not duplicate the same slot. Existing date-only history with a known scheduled time protects that slot; records without a reliable time conservatively protect their whole date. PR event identities and lateness limits are unchanged.

After a polling launch finishes, fails or is interrupted, its task returns from TODO to Inbox for result review. This applies to initial source launches and continuations, with manual approval or automatic start. Manual chat runs keep the card in place. A manual column move during the pending/running launch overrides the automatic return; a later observed chat turn also protects against stale completion. Polling stays stopped until explicitly rearmed.

For UI development, run `npm run dev` in `ui/`; its proxy forwards API requests to the daemon. Configure the explicit loopback `CTR_GO_UI_DEV_ORIGIN` when using a different browser origin. Go changes require a normal rebuild/restart, preserving Sync and tasks; no `/sync off`/`on` cycle is needed. See [ADR-035](docs/adr/ADR-035-local-task-board.md) and the [API contract](docs/process/local-task-board-api.md).

Yandex Messenger requests can use manual approval through Telegram or an explicitly configured auto-start. In standalone mode set `CTR_GO_YMESSENGER_REQUIRE_APPROVAL=false` to enable auto-start. When a launched turn reaches a terminal state, the adapter sends a short terminal reply back to the originating Messenger thread.

## App Server modes

- `spawned`: `codex-tg` owns a local stdio App Server.
- `daemon`: connect to the managed local daemon Unix socket.
- `websocket`: connect to an existing loopback WebSocket listener.

Shared modes fail closed and never silently spawn a private App Server. Do not expose App Server publicly.

## Primary configuration

Required:

- `CTR_GO_TELEGRAM_BOT_TOKEN`
- `CTR_GO_ALLOWED_USER_IDS` — exactly one id
- `CTR_GO_SYNC_GROUP_ID`
- `CTR_GO_DEFAULT_CWD`

Common optional settings:

- `CTR_GO_CONFIG`
- `CTR_GO_HOME`
- `CTR_GO_CODEX_BIN`
- `CTR_GO_CODEX_CHATS_ROOT`
- `CTR_GO_APP_SERVER_MODE`
- `CTR_GO_APP_SERVER_SOCKET`
- `CTR_GO_APP_SERVER_LISTEN`
- `CTR_GO_SYNC_INITIAL_TOPIC_LIMIT`
- `CTR_GO_SYNC_POLL_SECONDS`
- `CTR_GO_CONTROL_API_LISTEN`
- `CTR_GO_UI_STATIC_DIR`
- `CTR_GO_UI_DEV_ORIGIN`
- `CTR_GO_LOG_ENABLED`
- `CTR_GO_DIAGNOSTIC_LOGS`

See [`.env.example`](.env.example) for external adapters.

## Runtime commands

```powershell
ctr-go init
ctr-go doctor
ctr-go status
ctr-go repair
ctr-go daemon run
ctr-go service install
ctr-go service start
ctr-go service stop
ctr-go service restart
ctr-go service status
```

A Telegram `409 Conflict` means another process is polling the same bot token.

## Development

Source builds require the Go version declared in `go.mod`.

```powershell
go test ./...
go build -buildvcs=false ./...
```

Architecture and contracts:

- [Sync-only Telegram ADR](docs/adr/ADR-032-sync-only-telegram-surface.md)
- [Telegram contract matrix](docs/research/contract-matrix.md)
- [Regression map](docs/testing/regression-map.md)
- [Architecture](docs/wiki/Architecture.md)
- [Operations](docs/wiki/Operations.md)

## Security

Tokens, user ids, chat ids, SQLite databases, logs, local sessions, private paths, and screenshots are local secrets. Do not commit them. The optional local control API accepts loopback listeners only.
