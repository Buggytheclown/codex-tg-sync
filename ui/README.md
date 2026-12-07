# Local task board UI

React, TypeScript and Vite frontend for the daemon's loopback control API.
SQLite is the authority for tasks and source definitions; the UI refetches the existing
read model after commands, SSE invalidations, reconnects, window focus, and a
30-second reconciliation interval.

## Production

Run from `ui/`:

```sh
npm ci
npm test
npm run build
mkdir -p "$HOME/.codex-tg/ui"
cp -R dist/. "$HOME/.codex-tg/ui/"
```

Configure the daemon with `CTR_GO_CONTROL_API_LISTEN=127.0.0.1:8765` and an explicit
`CTR_GO_UI_STATIC_DIR` pointing to the expanded absolute path of
`$HOME/.codex-tg/ui`, then restart it. Set this in the daemon's configuration;
an export in an interactive shell does not configure an existing launchd service.
Install assets in the daemon's application directory because macOS privacy
restrictions can prevent launchd from reading a checkout under Documents while
the API still responds. Do not rely on the service's working directory or on
literal `$HOME` expansion inside a configuration value.
Open [the local board](http://127.0.0.1:8765). A missing build produces an explicit
503 instruction. Unknown `/v1` routes and missing assets never return the SPA.
No machine-specific paths belong in the repository.

For every production UI update, run the build and copy commands again, then
refresh the browser. `npm run build` only changes the checkout's `dist`; the
daemon serves the installed copy. UI asset updates do not require a Go rebuild.

The **Board history** button opens the SQLite event feed for the whole board,
including cards in the separate Done archive. Filter by event type, expand changes or
open the card's History. For older entries the feed shows the facts saved at
the time, including source and result when available.

Open **Done** for compact rows ordered by completion day, archive-wide search
and **Load more**. Use **Move task** in the selected card’s details to reopen it.
**Back to board** restores the board search and position. The
[composed archive example](http://127.0.0.1:6006/?path=/story/board-task-board--done-archive)
runs the search and reopen flow.

## Development

```sh
npm ci
npm run dev
```

The dev server listens on `127.0.0.1:5173` and proxies API requests to
`http://127.0.0.1:8765`. Set `VITE_API_TARGET` to a different loopback API origin
when needed. Configure `CTR_GO_UI_DEV_ORIGIN=http://127.0.0.1:5173` explicitly
for development: the proxy changes Host while retaining the browser's Origin.
Open the dev server using that exact origin. No wildcard CORS is used.

## Storybook

Use Node 22.13 or later in the Node 22 line, or Node 24. From `ui/`:

```sh
npm ci
npm run storybook
```

Open [the composed task board](http://127.0.0.1:6006/?path=/story/board-task-board--with-details).
Storybook uses the shipped React components and dark CSS. Its dev server
and its `npm run build-storybook` output use synthetic task, PR and polling
data. Serve the `storybook-static` output on its own localhost port for
static preview. Each board example has its own in-memory preferences.
Service links are inspectable in the examples.

| To change… | Start with… | Product code |
| --- | --- | --- |
| A primary or secondary form action | [Form actions](http://127.0.0.1:6006/?path=/story/elements-board-controls--form-actions). Use the primary treatment for the main submit and the default treatment for its companion. | [Workflow footer](src/Workflow.tsx), [control styles](src/style.css) |
| A label, hint or validation message | [Fields](http://127.0.0.1:6006/?path=/docs/elements-fields--docs). Use `Field` for a persistent label and help, then place feedback next to the form. | [Field](src/forms.tsx), [PR editor](src/PRControl.tsx) |
| A task row, connection or status | [Task rows](http://127.0.0.1:6006/?path=/docs/rows-task-row--docs), [row connections](http://127.0.0.1:6006/?path=/story/rows-connections--linked-and-empty), [status overview](http://127.0.0.1:6006/?path=/story/elements-statuses--status-overview). | [TaskCard and its parts](src/App.tsx), [ArcStatusBadge](src/PRStatusBadge.tsx) |
| A connection editor | [Link chat](http://127.0.0.1:6006/?path=/story/board-task-board--link-chat), [Add ticket](http://127.0.0.1:6006/?path=/story/board-task-board--add-ticket), [Add PR](http://127.0.0.1:6006/?path=/story/details-pr-link--empty), [ticket and Codex save errors](http://127.0.0.1:6006/?path=/story/rows-connections--edit-errors), [Chat selection in New task](http://127.0.0.1:6006/?path=/story/details-create-task--form). | [PRControl](src/PRControl.tsx), [TicketControl](src/TicketControl.tsx), [TaskChatDialog](src/forms.tsx), [ConnectionDialog](src/ConnectionDialog.tsx), [NewTaskChatField](src/NewTaskChatField.tsx) |
| A poller or its editor | [Card pollers](http://127.0.0.1:6006/?path=/docs/polling-row-poller--docs), [task rules](http://127.0.0.1:6006/?path=/docs/polling-task-rules--docs), [source settings and creation](http://127.0.0.1:6006/?path=/docs/polling-source-settings--docs). | [CardPollers](src/CardPollers.tsx), [PollingRules](src/PollingRules.tsx), [SourceEditor](src/SourceEditor.tsx) |
| Details and workflow feedback | [Task inspector](http://127.0.0.1:6006/?path=/story/details-task-inspector--overview), [retry Overview](http://127.0.0.1:6006/?path=/story/details-task-inspector--retry-save), [History with requests](http://127.0.0.1:6006/?path=/story/details-task-inspector--history), [confirm Done](http://127.0.0.1:6006/?path=/story/details-move-pr-to-done--confirmation). | [TaskInspector](src/App.tsx), [PRDoneDialog](src/PRDoneDialog.tsx) |
| Feedback, errors and retry | [Feedback overview](http://127.0.0.1:6006/?path=/docs/elements-feedback--docs) and [Retry details](http://127.0.0.1:6006/?path=/story/board-task-board--retry-details). | [App](src/App.tsx), [feedback styles](src/style.css) |
| Surfaces, text, spacing and focus | [Visual foundations](http://127.0.0.1:6006/?path=/docs/elements-visual-foundations--docs). | [Shared stylesheet](src/style.css) |
| Board layout and density | [40 px task rows](http://127.0.0.1:6006/?path=/story/board-task-board--aligned-rows), [Dense board](http://127.0.0.1:6006/?path=/story/board-task-board--dense-board). Use the story at desktop widths to compare wrapping, sticky section headings and collapsed lanes. The register includes ten rows in w/o PRs. | [App](src/App.tsx), [BoardSection](src/BoardSection.tsx) |

Connection dialogs place a flat Cancel button at the left edge. The single accent submit sits at the right edge, with an optional secondary action beside it. Keep feedback above this row.

Find reusable examples in `src/*.stories.tsx`. Each named example describes
when to choose its pattern. Use a separate story when layout, available actions
or recovery behavior changes. Show variations in color, label and icon side
by side. Link to an existing composed example when it already shows the
behavior. Render the product component for interactive examples. Verify the
result in Canvas at a width where the UI actually displays it. Keep mocks and reusable synthetic
data in [the Storybook fixture directory](src/storybook).

Start a visual change in [Visual foundations](http://127.0.0.1:6006/?path=/docs/elements-visual-foundations--docs).
Its examples use the production task row, action and selection colors, and measured form spacing.
Use the `withInspectorBody` decorator for standalone fields and form fragments so line wrapping and density match the inspector.
Use `Feedback` for local or board-wide notices that need an action. Pass the recovery control through `actions`, and use the warning theme for a paused workflow. Board sync diagnostics use the status dot beside Codex in `Elements/Board sync`. Hover or focus the dot for details.

The board and its stories share the dark Gravity UI theme. Use Gravity
`Button`, `Link`, `Checkbox`, `Disclosure` and `Dialog` for standard controls,
and reuse the input and single-select adapters in `src/controls.tsx` with
`Field` for labels and hints. Use the board tokens from [tokens.css](src/tokens.css)
when theming a control. Reuse product components for PR headings, statuses and
card pollers. For visual review, compare the dense board and the affected
stories in a desktop viewport under the shared dark theme. Check that long
titles fit, statuses remain readable and actions can be used without overlaps.

### Choosing a token

Use [tokens.css](src/tokens.css) for board appearance. The Gravity mappings, Storybook Manager, Docs and Canvas consume the same palette. Start with the nearest story in [Visual foundations](http://127.0.0.1:6006/?path=/docs/elements-visual-foundations--docs).

| Decision | Board convention |
| --- | --- |
| Color | Page, card and footer are the three solid surfaces. Use primary, secondary or muted text on them. Neutral fills and dividing lines use the shared white ink at fixed strengths. Links are blue, actions purple and observed PR states keep their semantic colors. Check text on its actual background, including filled labels. |
| Type | Meta for compact status details, caption for labels and hints, control for actions, body for card titles, section for group headings and title for the inspector. Use the existing regular, medium and bold font faces. |
| Space | 2, 4 and 6 px for details, 8 and 12 px within a group, 16, 20, 24 and 32 px between groups or along panel edges. Field and action spacing refer to this scale. |
| Shape and size | Small corners for chips, standard corners for controls and panels, card corners for larger groups. Buttons and search inputs use the Gravity radius for their size. Reserve pills for badges and use 50% for circles. Use the shared dot, icon, control and focus sizes when the role matches. |
| Motion | Fast for control feedback, standard for movement and expanded duration for disclosure. CSS transitions and Web Animations read the same timings. |

Let the form or card container set spacing between its groups. Use `Field`
for label, control and hint spacing. Keep mode hints inside their padded
action group, as shown in [PR launch hints](http://127.0.0.1:6006/?path=/story/board-task-board--pr-launch-hints).
Stack paired fields with the form spacing token when their container narrows.
For actions with wrapping titles, use a minimum control height and let the
row grow with its text. Keep related footer actions together when the footer wraps.

Keep component geometry local when it describes a specific constraint. Examples include the space for the priority selector, the shell's track minima and the rule label column. PR headings align participants in a shared column from 670 px and place them below the title on narrower lanes. Card widths 230/210 px change poller and priority layout. CSS query conditions require literal thresholds. Logo artwork, skeleton text lengths and drag landing keyframes describe individual shapes or gestures. For a new shared value, identify the role or layout threshold an existing step cannot cover.

## Operator behavior

- Sources stay in the left list, including paused sources. A source is a task
  with a `create_task` polling action and its own child task definition.
- A source has one settings page: **When to create a task** holds its trigger,
  schedule, explicit enable/pause action and diagnostics; **Task to create** holds title, prompt
  and working directory, plus model/reasoning and optional repeat-work settings.
  Saving the trigger and child definition uses one version-guarded command.
  Sources create new Inbox tasks. Manual launch requests wait for approval.
- Drag between active rows to reorder them within a PR or the unlinked list.
  Set status using the **Move task** control or a labeled drop target. Status changes preserve manual order.
  Reading a card never moves it. An invalid move to Polling opens its form.
  The **Done** button also accepts a card drop. Dropping completes the card and
  keeps the active board open.
- **No polling**, **Configured · paused**, and **Waiting** are separate labels.
  Settings are active only while the card is in Polling. Diagnostics show next
  check, last attempt, last success and an error when present.
- Running/completed are independent chat projections. A card without a run has
  neither label; failed and interrupted terminal runs are completed executions.
- Initial and continuation prompts are separate. Source edits affect future
  tasks; task Settings edits affect the selected task. Optional child waiting
  settings start inactive. Generated tasks link back to their source and keep
  independent copied settings. Scheduled repeat work requires an explicit
  positive PR ID; PR event placeholders cannot supply its reviewer or author.
  Pending requests retain
  their frozen prompt and execution settings.
- Use **Approve** in the task row or Overview to start the saved request.
  Open **Launch requests** in Overview to read the prompt and choose among
  multiple requests. **Start** in the Telegram Control topic accepts the same
  request. Control also handles Dismiss and general launch recovery.
- `?task=<id>` selects a card without changing it. **New task** has an optional Codex chat picker. Search recent chats, load an earlier page, or paste a thread ID or `codex://threads/<id>` link. Selecting an already linked chat with a matching card type and PR opens its existing card.
- **Esc** or a click outside the details panel clears its visible selection and
  shows a static, noninteractive placeholder. Reopening the same card restores
  its tab and unsaved explicit-save settings. Overview keeps its normal blur
  autosave; Esc during a drag first cancels the drag. The inspector's column and
  priority chips open checked menus with keyboard navigation. Escape closes an
  open menu first, preserving task selection.

`npm test` covers these boundaries and the PR condition validation. The Go
controlapi suite checks Host/Origin/JSON admission, conflicts, SSE invalidation,
and missing static/API assets.

## Appearance

The board uses an Arcanum-inspired dark theme with gray-purple surfaces, blue
links and purple primary actions. Shared color tokens in [tokens.css](src/tokens.css) cover
the board, inspector, forms, diagnostics and workflow states. The register uses locally bundled Source Sans 3 with 16 px task titles at regular weight (400). Other controls use YS Text from
`yastatic.net`; if the font CDN is unavailable, the system sans-serif fallback
keeps the board usable. Gravity UI controls use the same color tokens in the
board and Storybook.

Task details use a compact shared header: editable column, independent execution
state and priority on one row above the tabs. Overview starts with Description and holds the PR link and status.
Tracker and Codex shortcuts live in the task row, with Tracker editing
available on Task and Schedule cards. Descriptions grow to their full
content height while staying editable. The inspector scrolls when the content
exceeds the window.
Review/feedback icons follow the existing source classification and appear inline
at the beginning of the task title, including wrapped card titles.
The PR lane header shows participant avatars for reviewers in Outgoing, the author in Assigned, and both in Linked PRs when available. Reviewers carry a decision icon. Hover for the name and decision. Click anywhere on a header with cards to expand or collapse it, or use Enter or Space on its leading disclosure button. The PR number opens Arcanum and the merged PR action opens its own confirmation. A role badge identifies a role additional to the current section. The board shows associated tasks in manual order below each PR. The detail panel can show
cached PR metadata for an archived card without creating Arcanum polling demand.

### Manual PR processes

Use **+** beside the PR number to run a configured process, add a task linked to the PR, or configure the process list. Under **Configure processes**, choose **Add process** and enter its name, chat name and first prompt. The first prompt and chat name can include `{{pr_url}}`, `{{pr_id}}` and `{{pr_title}}`. Use `{{review_title}}` for the leading ticket or PR number plus the summary. Choosing an existing run offers its card and an explicit new run. The inspector shows launch errors and safe retry actions. See the [PR actions example](http://127.0.0.1:6006/?path=/story/elements-pr-actions-and-polling--actions) and the [process launch example](http://127.0.0.1:6006/?path=/story/board-task-board--run-pr-process).
In **Edit process**, expand **Execution settings** to see the inherited
working directory, model and reasoning. Set any field to override it for new
launches. Clear the directory or model, or select **Default** for reasoning,
to inherit again. The [process editor story](http://127.0.0.1:6006/?path=/story/board-task-board--configure-pr-processes)
uses the same [execution settings section](http://127.0.0.1:6006/?path=/story/elements-board-controls--form-disclosure)
as the task and source editors.


A blue dot beside a PR or release status shows that an active task watches that target. An active **Release** chip uses the same treatment as **PR watch**. See the [active release example](http://127.0.0.1:6006/?path=/story/elements-pr-actions-and-polling--active-release).

## Failed PR merge checks

Open the **Outgoing** gear and edit **Card polling** to watch for
**Required merge checks failed**, alone or alongside **Request changes**.
The **Create PR card** action chooses the initial column. Card rules run while
the card is in Polling. Source edits apply to future cards.

Closed issues and Approved are excluded. Pending, skipped and unknown are not
failures. Unchanged failures do not repeat after rearming/restart; an observed
retry followed by failure or a new published revision can wake the task again.
Retries that complete entirely between polls with the same end state are not
observable. Ask initial/continuation prompts to inspect PR feedback and merge
checks. Standard bootstrap prompts include this; saved prompts are preserved.
