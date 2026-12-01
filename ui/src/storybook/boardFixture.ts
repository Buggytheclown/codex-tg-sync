import { arcanumReviewLink, compactTask, defaultPolling, effectivePRID, emptyConfig } from "../model";
import type { BoardHistoryItem, Polling, Task, TaskEvent } from "../model";
import type { PersonalBoard } from "../PersonalPRBoard";
import { compareTasks, placeTask } from "../taskOrder";
import { normalizeTicketInput } from "../ticket";

export const demoPR = { review: "9101", conflicts: "9102", merged: "9103", discarded: "9104" } as const;
const stamp = "2026-01-15T09:00:00Z";

export function exampleTask(changes: Partial<Task> = {}): Task {
  return {
    id: "example-task", card_type: "task", title: "Write release notes", description: "",
    column: "todo", priority: "normal", position: 1, thread_id: "", source_url: "",
    source_key: "", config: emptyConfig(), version: 1, created_at: stamp, updated_at: stamp,
    requests: [], ...changes,
  };
}

export function exampleWaiting(prID: string = demoPR.review): Polling {
  return {
    type: "rules", mode: "once", action: { type: "return_task" },
    config: { rules: [{
      id: "demo-rule", title: "Review feedback",
      type: "pr_wait", config: { pr_id: prID, interval_seconds: 60, condition_groups: [["request_changes"], ["pr_merged"]] },
      action: { type: "return_task", column: "inbox" },
    }] },
  };
}

export function exampleSource(type: "pr_review_source" | "pr_changes_source" | "cron" = "pr_review_source"): Task {
  const source = {
    pr_review_source: { name: "Incoming review requests", title: "Review {{pr_title}}", description: "Open the changes and leave feedback." },
    pr_changes_source: { name: "Feedback on my PRs", title: "Address feedback on {{pr_title}}", description: "Review the requested changes." },
    cron: { name: "Weekly release checklist", title: "Check the weekly release", description: "Review the outstanding rollout tasks." },
  }[type];
  return exampleTask({
    title: source.name, column: "polling",
    polling: {
      ...defaultPolling(type),
      config: type === "cron" ? { cron: "0 9 * * 1", timezone: "UTC" } : {
        login: "demo-user", interval_seconds: 60,
        ...(type === "pr_changes_source" ? { condition_groups: [["request_changes"], ["merge_checks_failed"]] } : {}),
      },
      action: {
        type: "create_task", column: "inbox", initial_launch: { mode: "none" },
        child_definition: { title: source.title, description: source.description, config: emptyConfig() },
      },
    },
  });
}

export function examplePR() {
  return exampleTask({
    card_type: "pr", arcanum_pr_id: demoPR.review, source_key: `arcanum_changes:${demoPR.review}`,
    title: "Review payment retry behaviour",
    description: "Check the retry path and make sure a duplicate request leaves the balance unchanged.",
    column: "polling", priority: "high", thread_id: "storybook-example-thread",
    polling: exampleWaiting(),
    pr_status: {
      lifecycle: "open", common_status: "review_completed", label: "Review completed",
      last_attempt_at: stamp, last_success_at: stamp, stale: false, unavailable: false,
    },
  });
}

export function exampleSchedule(): Task {
  return exampleTask({
    card_type: "schedule", title: "Check the weekly report", column: "todo",
    polling: {
      ...defaultPolling("cron"), mode: "once", config: { cron: "0 9 * * 1", timezone: "UTC" },
      action: { type: "return_task", column: "inbox" },
    },
  });
}

export function exampleCard(task: Task) {
  return compactTask(task);
}

type SavedFields = Partial<Pick<Task, "title" | "description" | "priority" | "config" | "source_url" | "polling" | "column" | "position" | "ticket_url" | "thread_id" | "linked_pr_id" | "source_key" | "requests">>;
export type CreateExample = Pick<Task, "title"> & SavedFields & Pick<Partial<Task>, "card_type">;
type CardVersion = Pick<Task, "id" | "version">;
type PersonalPR = PersonalBoard["outgoing"]["items"][number];

const densePRs = {
  outgoing: [
    { id: "9111", summary: "Support monthly reconciliation when a partial refund arrives after the statement cutoff", common_status: "waiting_for_review", label: "Waiting for review" },
    { id: "9112", summary: "Retain request IDs across regional failover", common_status: "waiting_for_changes", label: "Waiting for changes" },
    { id: "9113", summary: "Document the migration for delayed settlements", common_status: "draft", label: "Draft" },
  ],
  assigned: [
    { id: "9114", summary: "Audit data exports for accounts with multiple settlement currencies", common_status: "waiting_for_checks", label: "Waiting for checks" },
    { id: "9115", summary: "Remove expired callbacks from the onboarding flow", common_status: "ready_to_merge", label: "Ready to merge" },
  ],
  linked: [
    { id: "9116", summary: "Backfill the invoice timeline for imported accounts", common_status: "waiting_for_review", label: "Waiting for review" },
  ],
} satisfies Record<"outgoing" | "assigned" | "linked", PersonalPR[]>;

// The regular fixture already includes the weekly schedule in w/o PRs.
function backlogExamples(): Partial<Task>[] {
  return [
    { title: "Найти пропущенный файл расчётов", column: "inbox", priority: "high", ticket_url: "https://st.yandex-team.ru/DEMO-51" },
    { title: "Watch the rounding fix through review", column: "polling", thread_id: "storybook-rounding-watch", polling: exampleWaiting(demoPR.conflicts) },
    { title: "Описать ручную сверку платежей", ticket_url: "https://st.yandex-team.ru/DEMO-67" },
    { title: "Сравнить итоговые суммы у провайдеров", column: "inbox", thread_id: "storybook-totals", execution: { last_seen_turn_status: "running" } },
    { title: "Удалить флаг старого экспорта", priority: "low" },
    { title: "Follow the retry rollout", column: "polling", priority: "high", thread_id: "storybook-retry-watch", polling: exampleWaiting(), ticket_url: "https://st.yandex-team.ru/DEMO-84" },
    { title: "Воспроизвести повторное выставление счёта", column: "inbox", thread_id: "storybook-invoice" },
    { title: "Update the support response", ticket_url: "https://st.yandex-team.ru/DEMO-92" },
    { title: "Сверить ежемесячный отчёт с журналом проводок", priority: "low", thread_id: "storybook-ledger" },
  ];
}

export function createBoardFixture(visitID: string = crypto.randomUUID(), { dense, longList, prSections, release }: { dense?: boolean; prSections?: boolean; longList?: boolean; release?: "assembling" | "released" | "retry" | "archive" } = {}) {
  const id = (key: string) => `storybook-${visitID}-${key}`;
  const sample: Task[] = [
    { ...examplePR(), id: id("review") },
    exampleTask({
      id: id("tests"), linked_pr_id: demoPR.review, title: "Add a retry regression test",
      description: "Keep the test case focused on a single payment.", ticket_url: "https://st.yandex-team.ru/DEMO-42",
      thread_id: "storybook-example-test-thread", column: "todo", execution: { last_seen_turn_status: "running" },
    }),
    { ...exampleSchedule(), id: id("schedule") },
    { ...exampleSource(), id: id("source") },
    exampleTask({ id: id("merged-inbox"), linked_pr_id: demoPR.merged, title: "Verify merged changes", column: "inbox" }),
    exampleTask({ id: id("merged-todo"), linked_pr_id: demoPR.merged, title: "Close the rollout checklist" }),
    exampleTask({ id: id("discarded-task"), linked_pr_id: demoPR.discarded, title: "Archive the abandoned experiment" }),
    exampleTask({ id: id("done"), title: "Record the previous rollout", column: "done", done_at: stamp }),
  ];
  if (dense) {
    const schedules = ["Morning reconciliation", "Weekly audit", "Check settlements", "Prepare a release",
      "Refresh inventory", "Verify retries", "Review incidents", "Monthly report"];
    schedules.forEach((title, index) => sample.push({
      ...exampleSource("cron"), id: id(`dense-source-${index}`), title, column: index === 1 ? "inbox" : "polling",
    }));
  }
  if (longList) {
    backlogExamples().forEach((task, index) => sample.push(exampleTask({
      ...task, id: id(`backlog-${index}`), position: (index + 2) * 1024,
    })));
  }
  if (prSections) {
    for (const type of ["pr_changes_source", "pr_review_source"] as const) {
      const task = exampleSource(type);
      const feedback = type === "pr_changes_source";
      const p = task.polling!;
      const definition = p.action.child_definition!;
      sample.push({
        ...task, id: id(type), source_key: feedback ? "source:arcanum_changes" : "source:arcanum_review",
        polling: {
          ...p, config: { login: "demo-user", interval_seconds: 60, on_discovery: feedback ? "wait_for_event" : "immediate" },
          action: {
            type: "create_task", column: "todo", initial_launch: feedback ? { mode: "manual" } : { mode: "trusted_authors", authors: ["demo-reviewer"] },
            pr_trusted_authors: feedback ? undefined : ["demo-reviewer"],
            child_definition: {
              ...definition, config: { ...definition.config, initial_prompt: feedback ? "Fix {{pr_url}}" : "Review {{pr_url}}" },
              polling: {
                type: "rules", mode: "once", action: { type: "return_task" },
                config: { rules: [{
                  id: feedback ? "feedback" : "review-wait", type: "pr_wait",
                  config: { pr_id: "{{pr_id}}", interval_seconds: 60, condition_groups: feedback ? [["request_changes"], ["merge_checks_failed"]] : [["new_commit", "all_answered"]] },
                  action: { type: "resume_task", column: "todo", prompt: feedback ? "Fix {{pr_url}}" : "Review updates in {{pr_url}}" },
                }] },
              },
            },
          },
        },
      });
    }
  }
  const tasks = new Map(sample.map(task => [task.id, task]));
  const archived = id("done");
  const history: BoardHistoryItem[] = [
    { id: id("history-move"), task_id: archived, kind: "moved", event_key: "",
      created_at: "2026-01-15T09:10:00Z", result_task_id: "", task_title: tasks.get(archived)!.title,
      payload: { from: "todo", to: "done" } },
    { id: id("history-edit"), task_id: archived, kind: "edited", event_key: "",
      created_at: "2026-01-15T09:05:00Z", result_task_id: "", task_title: tasks.get(archived)!.title,
      payload: { changes: [
        { path: ["title"], before: "Check rollout", after: tasks.get(archived)!.title },
        { path: ["description"], before: "Old scope\nInclude the payment flow.", after: "New scope\nVerify the rollout." },
      ] } },
    { id: id("history-creation"), task_id: id("source"), kind: "polling_event", event_key: "scheduled",
      created_at: stamp, result_task_id: archived, task_title: tasks.get(id("source"))!.title,
      result_task_title: tasks.get(archived)!.title, created_task_id: archived, created_column: "todo", payload: {} },
  ];
  let refreshed = false;
  let createdCount = 0;
  const selectedID = id(release === "retry" ? "merged-inbox" : "review");
  if (release) {
    const key = id("merged-inbox");
    const card = tasks.get(key)!;
    const rules: NonNullable<Polling["config"]["rules"]> = [{
      id: "demo-release-wait", type: "release_prod", config: { delay_minutes: 15 },
      action: { type: "resume_task", column: "todo", auto_start: true, prompt: "Verify the feature in production." },
    }];
    if (release === "assembling") rules.unshift({
      id: "demo-merge-done", type: "pr_wait", config: { pr_id: demoPR.merged, interval_seconds: 60, condition_groups: [["pr_merged"]] },
      action: { type: "return_task", column: "done" },
    });
    tasks.set(key, { ...card, thread_id: release === "assembling" ? "" : "demo-rollout-chat",
      polling: { type: "rules", mode: "once", action: { type: "return_task" }, config: { rules } },
      requests: release === "retry" ? [{ id: "demo-launch-retry", status: "failed", release_retry: true,
        error_summary: "Синк прервался до отправки промпта", created_at: stamp, prompt: "Verify the feature in production." }] : [],
    });
  }
  if (dense) {
    const selected = tasks.get(selectedID)!;
    tasks.set(selectedID, {
      ...selected,
      title: "Review payment retries when the provider confirms a duplicate after the original request timed out",
    });
    for (const pr of [...densePRs.outgoing, ...densePRs.assigned, ...densePRs.linked]) {
      const card = exampleTask({ id: id(pr.id), linked_pr_id: pr.id, title: pr.summary, column: "inbox" });
      tasks.set(card.id, card);
    }
  }
  const related = (pr: string) => [...tasks.values()].filter(task => task.column !== "done" && effectivePRID(task) === pr).sort(compareTasks);
  const closedPRs: PersonalPR[] = [
    { id: demoPR.merged, summary: "Rollout checklist", reviewers: [{ name: "demo-owner", action: "sticky_ship" }], lifecycle: "merged", common_status: "merged", label: "Merged", outgoing: true, ...(release && {
      release: release === "assembling" ? { key: "payments", process: "Payments release", status: "assembling", url: "https://a.yandex-team.ru/services/example/ci/releases/timeline?id=release" }
        : { key: "payments:28", process: "Payments release", status: "in production", version: "28", url: "https://a.yandex-team.ru/services/example/ci/releases/flow?id=release&version=28" },
      other_releases: release === "assembling" ? [] : [{ key: "payments:27", process: "Payments release", status: "canceled", version: "27", url: "https://a.yandex-team.ru/services/example/ci/releases/flow?id=release&version=27" }],
    }) },
    { id: demoPR.discarded, summary: "Retry experiment", lifecycle: "discarded", common_status: "discarded", label: "Discarded", outgoing: true },
  ];
  if (release === "archive") {
    closedPRs.push({ ...closedPRs[0], id: "9120", summary: "Release PR without cards", other_releases: [] });
    tasks.set(id("other-project"), exampleTask({
      ...tasks.get(id("merged-inbox"))!,
      id: id("other-project"), title: "Wait for a PR outside monitored releases", column: "polling", linked_pr_id: "9121",
    }));
    closedPRs.push({ ...closedPRs[0], id: "9121", summary: "PR outside monitored releases", release: undefined, other_releases: [] });
  }
  const releaseRows = (archive: boolean) => {
    const ended = release === "archive" && tasks.get(id("merged-inbox"))?.column === "done";
    return closedPRs.filter(pr => related(pr.id).length || release === "archive" && pr.release && !ended ||
      archive && [...tasks.values()].some(task => task.column === "done" && effectivePRID(task) === pr.id))
      .map(pr => ended && pr.release ? { ...pr, release_inactive: true } : pr);
  };
  const eligibleForDone = (pr: string) => related(pr).filter(task => pr !== demoPR.merged ||
    !task.polling?.config.rules?.some(rule => rule.type === "release_prod"));
  function extraPRs(section: keyof typeof densePRs): PersonalPR[] {
    return dense ? densePRs[section].filter(pr => section !== "linked" || related(pr.id).length > 0)
      .map(pr => ({ lifecycle: "open", author: "demo-author", updated_at: "2026-01-14T09:00:00Z", ...pr })) : [];
  }
  function save(taskID: string, version: number, fields: SavedFields) {
    const task = tasks.get(taskID);
    if (!task || task.version !== version) return;
    const updated = {
      ...task, ...fields, version: task.version + 1, updated_at: stamp,
      done_at: fields.column === "done" ? stamp : task.done_at,
    };
    tasks.set(taskID, updated);
    return updated;
  }
  return {
    selectedID,
    create(input: CreateExample) {
      const source = input.source_url?.trim() ?? "";
      const candidate = arcanumReviewLink(source)?.id ?? source.replace(/^#/, "");
      const prID = input.card_type === "pr" && /^[1-9]\d*$/.test(candidate) ? candidate : undefined;
      const ticket = normalizeTicketInput(input.ticket_url ?? "");
      const title = input.title?.trim() || (input.thread_id ? `Chat ${input.thread_id}` : "");
      if (!title || ticket === undefined || (input.card_type === "pr" && (!prID || ticket))) return;
      if (input.thread_id) {
        const owner = [...tasks.values()].find(task => task.thread_id === input.thread_id);
        if (owner) return owner.card_type === input.card_type && (!prID || owner.arcanum_pr_id === prID) ? owner : undefined;
      }
      if (prID) {
        const existing = [...tasks.values()].find(task => task.card_type === "pr" && effectivePRID(task) === prID);
        if (existing) return input.thread_id ? undefined : existing;
      }
      const task = exampleTask({
        card_type: input.card_type ?? "task", title, thread_id: input.thread_id ?? "", description: input.description ?? "",
        column: input.column ?? "todo", priority: input.priority ?? "normal", config: input.config ?? emptyConfig(),
        source_url: prID ? `https://a.yandex-team.ru/review/${prID}` : source, arcanum_pr_id: prID,
        ticket_url: ticket, linked_pr_id: input.linked_pr_id, polling: input.polling, id: id(`created-${++createdCount}`),
      });
      tasks.set(task.id, task);
      return task;
    },
    history: (type: string) => ({ items: history.filter(event => {
      if (!type) return true;
      if (type === "created") return !!event.created_task_id;
      if (type === "status") return event.kind === "moved";
      return event.kind === type;
    }) }),
    details: (taskID: string) => tasks.get(taskID),
    cards: (archive: boolean) => [...tasks.values()]
      .filter(task => (task.column === "done") === archive).map(exampleCard),
    events: (taskID: string): TaskEvent[] => tasks.has(taskID) ? [{
      id: id("event"), task_id: taskID, kind: "created", event_key: id("created"),
      created_at: stamp, result_task_id: "", payload: { title: "Demo task created" },
    }] : [],
    personalPRs: (archive = false): PersonalBoard => ({
      releases_enabled: !!release,
      outgoing: { status: "current", items: [{
        id: demoPR.review, summary: "Payment retries · clarify duplicate handling", lifecycle: "open",
        author: "demo-user", reviewers: [{ name: "demo-reviewer", action: "ship" }, { name: "demo-owner", action: "comment" }], issues: ["DEMO-42"],
        updated_at: stamp, common_status: "review_completed", label: "Review completed",
      }, ...extraPRs("outgoing")] },
      assigned: { status: "current", items: [{
        id: demoPR.conflicts, summary: refreshed ? "Currency rounding · refreshed snapshot" : "Currency rounding",
        lifecycle: "open", author: "demo-reviewer", common_status: "conflicts", label: "Conflicts",
      }, ...(longList ? [{
        id: "9117", summary: "Align invoice posting dates", lifecycle: "open", author: "demo-author",
        common_status: "waiting_for_review", label: "Waiting for review",
      }] : []), ...extraPRs("assigned")] },
      linked: [...releaseRows(archive), ...extraPRs("linked")],
    }),
    refreshPRs() { refreshed = true; },
    save,
    move(taskID: string, version: number, column: Task["column"], beforeID?: string) {
      const task = tasks.get(taskID);
      if (!task || task.version !== version) return;
      const lane = [...tasks.values()].filter(item => effectivePRID(item) === effectivePRID(task));
      for (const item of placeTask(lane, task, column, beforeID, stamp)) {
        tasks.set(item.id, item.id === taskID
          ? { ...item, version: version + 1, updated_at: stamp }
          : item);
      }
      return tasks.get(taskID);
    },
    preview: (pr: string) => closedPRs.some(item => item.id === pr)
      ? eligibleForDone(pr).map(({ id, version, title, column }) => ({ id, version, title, column }))
      : [],
    completePR(pr: string, submitted: CardVersion[]) {
      const active = eligibleForDone(pr);
      if (!closedPRs.some(item => item.id === pr) || !active.length || active.length !== submitted.length ||
        !active.every(task => submitted.some(card => card.id === task.id && card.version === task.version))) return;
      return active.map(task => exampleCard(save(task.id, task.version, { column: "done" })!));
    },
  };
}
