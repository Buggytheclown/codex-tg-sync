import { http, HttpResponse, sse } from "msw";
import type { PRProcess } from "../PRProcessDialog";
import { setupWorker } from "msw/browser";
import { mswLoader } from "msw-storybook-addon/csf3";
import { createBoardFixture, demoPR, exampleCard } from "./boardFixture";
import type { CreateExample } from "./boardFixture";
import { compareDoneTasks } from "../doneChronology";
import type { DoneArchivePage } from "../DoneArchive";
import { arcanumReviewLink, defaultPolling, effectivePRID } from "../model";
import type { Column, Priority, Task } from "../model";
import type { BoardViewStorage } from "../usePRBoardPreferences";

const readinessPath = "/v1/storybook-ready";
const readinessHeader = "x-storybook-fixture";

const loadMSW = mswLoader(async () => {
  const worker = setupWorker(http.get(readinessPath, () =>
    new HttpResponse(null, { status: 204, headers: { [readinessHeader]: "ready" } })));
  await worker.start({
    quiet: true,
    onUnhandledRequest(request, print) {
      const { pathname } = new URL(request.url);
      if (pathname === "/v1" || pathname.startsWith("/v1/") || pathname === "/health") print.error();
    },
  });
  return worker;
});

type LoaderContext = Parameters<typeof loadMSW>[0];
let activeNetwork: symbol | undefined;

export async function loadMockNetwork(context: Pick<LoaderContext, "parameters" | "abortSignal">) {
  // The addon uses parameters and attaches its worker to the story context.
  const loaderContext = context as LoaderContext & { msw: ReturnType<typeof setupWorker> };
  await loadMSW(loaderContext);
  const owner = Symbol();
  activeNetwork = owner;
  const releaseNetwork = () => {
    context.abortSignal.removeEventListener("abort", releaseNetwork);
    if (activeNetwork !== owner) return;
    activeNetwork = undefined;
    loaderContext.msw.resetHandlers();
  };
  context.abortSignal.addEventListener("abort", releaseNetwork, { once: true });
  try {
    const response = await fetch(readinessPath, { signal: context.abortSignal });
    if (response.headers.get(readinessHeader) !== "ready") {
      throw new Error("Storybook API mocks did not respond. Reload the preview to restart the test worker.");
    }
  } catch (error) {
    releaseNetwork();
    throw error;
  }
  return { releaseNetwork };
}

export const trackerLookup = http.post("/v1/tracker/lookup", () =>
  HttpResponse.json({ summary: "Add a retry regression test", url: "https://st.yandex-team.ru/DEMO-42" }));

export const recentChats = http.get("/v1/threads", ({ request }) => new URL(request.url).searchParams.get("cursor")
  ? HttpResponse.json({ threads: [{ id: "demo-chat-earlier", title: "Prepare settlement report" }] })
  : HttpResponse.json({
    threads: [
      { id: "demo-chat-retry", title: "Review payment retries" },
      { id: "demo-chat-invoice", title: "Investigate an invoice mismatch" },
    ],
    next_cursor: "demo-next-page",
  }));

export type BoardOptions = {
  details?: "empty" | "loading" | "failOnce";
  slowOverview?: boolean;
  refresh?: boolean;
  dense?: boolean;
  prSections?: boolean;
  longList?: boolean;
  pausedWatch?: boolean;
  syncNotice?: string;
  release?: "assembling" | "released" | "retry" | "archive";
};

function wait(signal: AbortSignal, duration?: number) {
  if (signal.aborted) return Promise.resolve();
  return new Promise<void>(resolve => {
    const timeout = duration === undefined ? undefined : setTimeout(finish, duration);
    signal.addEventListener("abort", finish, { once: true });
    function finish() {
      clearTimeout(timeout);
      signal.removeEventListener("abort", finish);
      resolve();
    }
  });
}

type SaveBody = Partial<Pick<Task, "title" | "description" | "priority" | "config" | "source_url" | "polling">> & {
  expected_version: number;
};

const failure = (status: number, error: string) => HttpResponse.json({ error }, { status });

export function createBoardSession(options: BoardOptions) {
  const board = createBoardFixture(undefined, options);
  const preferences = new Map<string, string>();
  if (options.pausedWatch || options.longList) {
    if (options.pausedWatch) {
      const card = board.details(board.selectedID)!;
      board.move(card.id, card.version, "inbox");
    }
    const watch = defaultPolling();
    board.create({ card_type: "pr", source_url: demoPR.conflicts, title: "Review the conflict resolution",
      thread_id: "storybook-conflict-chat", column: "inbox", polling: { ...watch, config: { ...watch.config, pr_id: demoPR.conflicts } } });
    if (options.pausedWatch) {
      preferences.set("codex-tg.pr-sections.v1", JSON.stringify(["assigned", "outgoing"]));
      for (const id of [demoPR.conflicts, demoPR.review]) preferences.set(`codex-tg.pr-collapsed.${id}`, "true");
    }
  }
  if (options.longList) {
    for (const id of [demoPR.merged, demoPR.discarded]) preferences.set(`codex-tg.pr-collapsed.${id}`, "true");
  }
  const lifetime = new AbortController();
  const { signal } = lifetime;
  if (options.dense) {
    preferences.set("codex-tg.pr-sections.v1", JSON.stringify(["assigned"]));
    preferences.set("codex-tg.pr-collapsed.9112", "true");
  }
  const viewStorage: BoardViewStorage = {
    getItem: key => preferences.get(key) ?? null,
    setItem: (key, value) => { preferences.set(key, value); },
    removeItem: key => { preferences.delete(key); },
    key: index => [...preferences.keys()][index] ?? null,
    get length() { return preferences.size; },
  };
  let rejectDetailsOnce = options.details === "failOnce";
  const reviewPrompt = "$arc-pr-review-stefania {{pr_url}}";
  let processes: PRProcess[] = [
    { id: "review", version: 1, name: "PR review", kind: "review", chat_name: "Ревью {{review_title}}", prompt: reviewPrompt },
    { id: "explain", version: 1, name: "PR объяснить", kind: "custom", chat_name: "Разбор #{{pr_id}}", prompt: "Объясни {{pr_url}}" },
  ];
  const executionDefaults = {
    custom: { cwd: { value: "/workspace/tools", source: "external_default" }, model: { value: "", source: "codex_default" }, reasoning_effort: { value: "", source: "codex_default" } },
    review: { cwd: { value: "/workspace/review", source: "review_source" }, model: { value: "example-review-model", source: "review_source" }, reasoning_effort: { value: "medium", source: "review_source" } },
  };
  const latestRun = new Map<string, string>();
  const handlers = [
    http.get("/v1/pr-processes", () => HttpResponse.json({ processes, review_prompt: reviewPrompt, execution_defaults: executionDefaults })),
    http.post<never, PRProcess>("/v1/pr-processes", async ({ request }) => {
      const draft = await request.json();
      const saved = { ...draft, id: draft.id || crypto.randomUUID(), version: draft.version + 1 };
      processes = [...processes.filter(p => p.id !== saved.id), saved];
      return HttpResponse.json(saved);
    }),
    http.delete("/v1/pr-processes/:id", ({ params }) => {
      processes = processes.filter(p => p.id !== params.id);
      return HttpResponse.json(true);
    }),
    http.post<{id: string}, {process_id: string; previous?: string}>("/v1/personal-prs/:id/run-process", async ({ params, request }) => {
      const input = await request.json();
      const p = processes.find(process => process.id === input.process_id);
      if (!p) return failure(404, "Unknown process");
      const key = params.id + "/" + p.id;
      const existing = latestRun.get(key);
      if (existing && input.previous !== existing) return HttpResponse.json({ existing: true, task_id: existing });
      const run = crypto.randomUUID();
      const task = board.create({ title: p.name + " · PR #" + params.id });
      if (!task) return failure(400, "Could not create demo task");
      board.save(task.id, task.version, { linked_pr_id: params.id, source_key: "manual_pr:" + run,
        requests: [{id: run, status: "starting", created_at: task.created_at, prompt: p.prompt}] });
      latestRun.set(key, task.id);
      return HttpResponse.json({existing: false, task_id: task.id});
    }),
    trackerLookup, recentChats,
    http.get("https://center.yandex-team.ru/user/avatar/:name/32/square", ({ params }) => {
      const fill = params.name === "demo-reviewer" ? "#88659f" : "#527a8b";
      const portrait = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="${fill}"/><g fill="#efe7df"><circle cx="16" cy="12" r="6"/><ellipse cx="16" cy="31" rx="12" ry="11"/></g></svg>`;
      return new HttpResponse(portrait, { headers: { "Content-Type": "image/svg+xml" } });
    }),
    http.post<never, CreateExample>("/v1/tasks", async ({ request }) => {
      const input = await request.json();
      if (signal.aborted) return failure(410, "Example closed.");
      const task = board.create(input);
      return task ? HttpResponse.json(task, { status: 201 }) : failure(400, "Enter a title and valid links.");
    }),
    http.get("/v1/task-cards", ({ request }) =>
      HttpResponse.json(board.cards(new URL(request.url).searchParams.get("column") === "done"))),
    http.get("/v1/done-archive", ({ request }) => {
      const params = new URL(request.url).searchParams;
      const query = (params.get("q") || "").toLowerCase();
      const after = Number(params.get("cursor") || 0);
      const done = board.cards(true);
      const pr = arcanumReviewLink(query)?.id || query.replace(/^#/, "");
      const matches = done.filter(card => card.title.toLowerCase().includes(query) ||
        card.ticket_url?.toLowerCase().includes(query) || effectivePRID(card) === pr).sort(compareDoneTasks);
      const page: DoneArchivePage = {
        items: matches.slice(after, after + 50).map(card => ({
          id: card.id, title: card.title, version: card.version, done_at: card.done_at,
          ticket_url: card.ticket_url, pr_id: effectivePRID(card),
        })),
        next_cursor: matches.length > after + 50 ? String(after + 50) : undefined,
        has_archive: !!done.length,
      };
      return HttpResponse.json(page);
    }),
    http.get("/v1/personal-prs", ({ request }) => {
      const snapshot = board.personalPRs(new URL(request.url).searchParams.get("done") === "true");
      return HttpResponse.json(options.syncNotice ? {
        ...snapshot,
        assigned: { status: "error", items: [] },
        ticket_match_notice: options.syncNotice,
      } : snapshot);
    }),
    sse<{ invalidate: string }>("/v1/task-events", ({ client, request }) => {
      if (!options.refresh) return;
      void wait(AbortSignal.any([signal, request.signal]), 1200).then(() => {
        if (signal.aborted || request.signal.aborted) return;
        board.refreshPRs();
        client.send({ event: "invalidate", data: "{}" });
      });
    }),
    http.get<{ id: string }>("/v1/tasks/:id", async ({ params }) => {
      if (options.details === "loading" && params.id === board.selectedID) await wait(signal);
      if (signal.aborted) return failure(410, "Example closed.");
      if (rejectDetailsOnce && params.id === board.selectedID) {
        // Initial card reads and the event stream can trigger overlapping detail requests.
        await wait(signal, 500);
        if (signal.aborted) return failure(410, "Example closed.");
        rejectDetailsOnce = false;
        return failure(503, "Could not load task details.");
      }
      const task = board.details(params.id);
      return task ? HttpResponse.json(task) : failure(404, "Unknown demo task.");
    }),
    http.get("/v1/board-history", ({ request }) =>
      HttpResponse.json(board.history(new URL(request.url).searchParams.get("type") ?? ""))),
    http.get<{ id: string }>("/v1/tasks/:id/events", ({ params }) => HttpResponse.json(board.events(params.id))),
    http.get("/v1/tasks/:id/chat-name", () => HttpResponse.json({ name: "Review payment retries" })),
    http.put<{ id: string }, { expected_version: number; polling: Task["polling"] }>("/v1/tasks/:id/polling", async ({ params, request }) => {
      const { expected_version, polling } = await request.json();
      const saved = board.save(params.id, expected_version, { polling });
      return saved ? HttpResponse.json(saved) : failure(409, "Demo source or version changed.");
    }),
    http.patch<{ id: string }, SaveBody>("/v1/tasks/:id", async ({ params, request }) => {
      const { expected_version, ...fields } = await request.json();
      await wait(signal, options.slowOverview ? 1800 : 350);
      if (signal.aborted) return failure(410, "Example closed.");
      const saved = board.save(params.id, expected_version, fields);
      return saved ? HttpResponse.json(saved) : failure(409, "Demo task or version changed.");
    }),
    http.post<{ id: string }, { expected_version: number; priority: Priority }>(
      "/v1/tasks/:id/priority", async ({ params, request }) => {
        const { expected_version, priority } = await request.json();
        if (signal.aborted) return failure(410, "Example closed.");
        const updated = board.save(params.id, expected_version, { priority });
        return updated ? HttpResponse.json(exampleCard(updated)) : failure(409, "Demo task or version changed.");
      },
    ),
    http.post<{ id: string }, { expected_version: number; ticket_url: string }>(
      "/v1/tasks/:id/ticket", async ({ params, request }) => {
        const { expected_version, ticket_url } = await request.json();
        if (signal.aborted) return failure(410, "Example closed.");
        const updated = board.save(params.id, expected_version, { ticket_url });
        return updated ? HttpResponse.json(exampleCard(updated)) : failure(409, "Demo task or version changed.");
      },
    ),
    http.post<{ id: string }, { expected_version: number; pr: string }>(
      "/v1/tasks/:id/pr-link", async ({ params, request }) => {
        const { expected_version, pr } = await request.json();
        const saved = board.save(params.id, expected_version, { linked_pr_id: arcanumReviewLink(pr)?.id || "" });
        return saved ? HttpResponse.json(exampleCard(saved)) : failure(409, "Demo task or version changed.");
      },
    ),
    http.post<{ id: string }, { request_id: string }>("/v1/tasks/:id/launch-retry", async ({ params, request }) => {
      const { request_id } = await request.json();
      const task = board.details(params.id);
      if (!task?.requests.some(r => r.id === request_id && r.release_retry)) return failure(409, "Launch is no longer retryable.");
      board.save(task.id, task.version, { requests: task.requests.map(r => r.id === request_id
        ? { ...r, release_retry: false, status: "starting", error_summary: undefined } : r) });
      return HttpResponse.json(true);
    }),
    http.post<{ id: string }, { expected_version: number; thread_id: string }>(
      "/v1/tasks/:id/chat", async ({ params, request }) => {
        const { expected_version, thread_id } = await request.json();
        const saved = board.save(params.id, expected_version, { thread_id });
        return saved ? HttpResponse.json(saved) : failure(409, "Demo task or version changed.");
      },
    ),
    http.post<{ id: string }, { expected_version: number }>(
      "/v1/tasks/:id/create-chat", async ({ params, request }) => {
        const { expected_version } = await request.json();
        const thread_id = `demo-chat-${params.id}`;
        const saved = board.save(params.id, expected_version, { thread_id });
        return saved ? HttpResponse.json({ thread_id, state: "ready", fresh: false }) : failure(409, "Demo task or version changed.");
      },
    ),
    http.post<{ id: string; operation: string }, { expected_version: number; column: Column; before_task_id?: string }>(
      "/v1/tasks/:id/:operation", async ({ params, request }) => {
        if (params.operation !== "move" && params.operation !== "reorder") {
          return failure(501, "This action is outside the board example.");
        }
        const { expected_version, column, before_task_id } = await request.json();
        if (signal.aborted) return failure(410, "Example closed.");
        const saved = board.move(params.id, expected_version, column, before_task_id);
        return saved ? HttpResponse.json(saved) : failure(409, "Demo task or version changed.");
      },
    ),
    http.get<{ id: string }>("/v1/personal-prs/:id/move-to-done", ({ params }) =>
      HttpResponse.json(board.preview(params.id))),
    http.post<{ id: string }, { cards: Pick<Task, "id" | "version">[] }>(
      "/v1/personal-prs/:id/move-to-done", async ({ params, request }) => {
        const { cards } = await request.json();
        if (signal.aborted) return failure(410, "Example closed.");
        const moved = board.completePR(params.id, cards);
        return moved ? HttpResponse.json(moved) : failure(409, "Demo cards changed.");
      },
    ),
  ];
  return {
    id: board.selectedID,
    selectedID: options.details === "empty" ? null : board.selectedID,
    getViewStorage: () => viewStorage,
    handlers,
    stop: () => lifetime.abort(),
  };
}

export function setBoardStorySelection(selectedID: string | null) {
  // Preserve Storybook's routing parameters when the product sets its task deep link.
  const url = new URL(window.location.href);
  const previousTask = url.searchParams.get("task");
  function selectTask(taskID: string | null) {
    const current = new URL(window.location.href);
    if (taskID) current.searchParams.set("task", taskID);
    else current.searchParams.delete("task");
    window.history.replaceState(window.history.state, "", current);
  }
  selectTask(selectedID);
  return () => selectTask(previousTask);
}
