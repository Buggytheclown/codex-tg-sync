export const columns = ["inbox", "todo", "polling", "done"] as const;
export type Column = (typeof columns)[number];
export const labels: Record<Column, string> = {
  inbox: "Inbox",
  todo: "TODO",
  polling: "Polling",
  done: "Done",
};
export type ExecutionSettings = {
  cwd: string;
  model: string;
  reasoning_effort: string;
  approval_policy: string;
  approvals_reviewer: string;
  sandbox_mode: string;
};
export type TaskConfig = {
  initial_prompt: string;
  continuation_prompt: string;
  execution: ExecutionSettings;
};
export type PollConfig = {
  on_discovery?: "immediate" | "wait_for_event";
  delay_minutes?: number;
  rules?: PollingRule[];
  condition_groups?: string[][];
  check_merge_failures?: boolean;
  login?: string;
  pr_id?: string;
  author?: string;
  conditions?: string[];
  complete_on_merge?: boolean;
  interval_seconds?: number;
  cron?: string;
  timezone?: string;
  max_lateness?: string;
};
export type LaunchPolicy = {
  mode: "manual" | "trusted_authors" | "auto" | "none";
  authors?: string[];
};
export type Polling = {
  task_id?: string;
  type: string;
  mode: string;
  config: PollConfig;
  action: {
    type: string;
    column?: "inbox" | "todo" | "done";
    prompt?: string;
    auto_start?: boolean;
    child_definition?: Definition;
    initial_launch?: LaunchPolicy;
    pr_trusted_authors?: string[];
  };
  cursor?: unknown;
  generation?: number;
  next_check_at?: string;
  last_attempt_at?: string;
  last_success_at?: string;
  last_error?: string;
};
export type PollingRule = Pick<Polling, "type" | "config" | "action"> & { id: string; title?: string };
export type RequestInfo = {
  can_approve?: boolean;
  release_retry?: boolean;
  pr_polling_launch?: boolean;
  pr_polling_retry?: boolean;
  id: string;
  status: string;
  prompt: string;
  error_summary?: string;
  thread_id?: string;
  created_at: string;
  target_thread_id?: string;
};
export type Priority = "low" | "normal" | "high";
export type CardType = "task" | "pr" | "schedule";
export type PRStatus = { lifecycle: string; common_status: string; label: string; last_attempt_at: string; last_success_at: string; stale: boolean; unavailable: boolean };
export type Task = {
  card_type?: CardType | "";
  arcanum_pr_id?: string;
  linked_pr_id?: string;
  pr_status?: PRStatus;
  priority?: Priority;
  id: string;
  title: string;
  description: string;
  column: Column;
  position: number;
  thread_id: string;
  source_url: string;
  ticket_url?: string;
  source_key: string;
  source_task_id?: string;
  source_author?: string;
  config: TaskConfig;
  version: number;
  created_at: string;
  updated_at: string;
  done_at?: string;
  polling?: Polling;
  execution?: {
    last_seen_turn_status?: string;
    last_seen_thread_status?: string;
    last_poll_at?: string;
  };
  requests: RequestInfo[];
};
export type CardPollingRule = {
  delay_minutes?: number;
  type: string;
  title?: string;
  pr_id?: string;
  condition_groups?: string[][];
  next_scheduled_at?: string;
  suppressed?: boolean;
};
export type PollingSummary = Pick<Polling, "type" | "mode" | "next_check_at" | "last_attempt_at" | "last_success_at" | "last_error"> & { action: { type: string }; problem: string; rules?: CardPollingRule[] };
export type TaskCard = Omit<Task, "config" | "polling" | "requests"> & { polling?: PollingSummary; requests: Pick<RequestInfo, "id" | "status" | "can_approve" | "error_summary">[] };
export function effectivePRID(card: Pick<Task,"card_type"|"source_url"|"arcanum_pr_id"|"linked_pr_id">) {
  return card.card_type === "pr" ? card.arcanum_pr_id || arcanumReviewLink(card.source_url)?.id : card.linked_pr_id;
}

export function compactTask(task: Task, rules?: CardPollingRule[]): TaskCard {
  const { card_type, arcanum_pr_id, linked_pr_id, pr_status, id, title, description, column, position, thread_id, source_url,
    source_key, source_task_id, source_author, priority, ticket_url, version, created_at, updated_at, done_at,
    execution, polling, requests } = task;
  if (polling && !rules) {
    const configured = polling.type === "rules" ? polling.config.rules || [] : [polling];
    const releaseWait = configured.some(rule => rule.type === "release_prod");
    rules = configured.map(rule => {
      const { type, config, action } = rule;
      const groups = config.condition_groups || config.conditions?.map(condition => [condition]);
      const suppressed = releaseWait && type === "pr_wait" && action.column === "done"
        && !!groups?.length && groups.every(group => group.includes("pr_merged"));
      return { type, title: "title" in rule ? rule.title : undefined, pr_id: config.pr_id,
        delay_minutes: config.delay_minutes, condition_groups: groups, suppressed };
    });
  }
  return {
    card_type, arcanum_pr_id, linked_pr_id, pr_status,
    id, title, description, column, position, thread_id, source_url, source_key,
    source_task_id, source_author, priority: priority || "normal", ticket_url: ticket_url || "", version, created_at, updated_at, done_at,
    ...(execution ? { execution: {
      last_seen_turn_status: execution.last_seen_turn_status,
      last_seen_thread_status: execution.last_seen_thread_status,
      last_poll_at: execution.last_poll_at,
    } } : {}),
    requests: requests.map(({ id, status, can_approve, error_summary }) => ({ id, status, can_approve, error_summary })),
    ...(polling ? { polling: {
      type: polling.type, mode: polling.mode, action: { type: polling.action.type },
      next_check_at: polling.next_check_at, last_attempt_at: polling.last_attempt_at,
      last_success_at: polling.last_success_at, last_error: polling.last_error,
      problem: pollingProblem(polling), rules,
    } } : {}),
  };
}
export type Definition = {
 card_type?: CardType;
  title: string;
  description: string;
  config: TaskConfig;
  polling?: Polling;
};
export type TaskEvent = {
  id: string;
  task_id: string;
  kind: string;
  event_key: string;
  created_at: string;
  result_task_id: string;
  payload: unknown;
};
export type BoardHistoryItem = TaskEvent & {
  task_title: string;
  result_task_title?: string;
  created_task_id?: string;
  created_column?: string;
};
export type BoardHistoryPage = { items: BoardHistoryItem[]; next_cursor?: string };

export const emptyConfig = (): TaskConfig => ({
  initial_prompt: "",
  continuation_prompt: "",
  execution: {
    cwd: "",
    model: "",
    reasoning_effort: "",
    approval_policy: "on-request",
    approvals_reviewer: "auto_review",
    sandbox_mode: "workspace-write",
  },
});
export const defaultPolling = (type = "pr_wait"): Polling => ({
  type,
  mode: type === "pr_wait" ? "once" : "repeat",
  config:
    type === "cron"
      ? {
          cron: "0 9 * * 1",
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
          max_lateness: "5m",
        }
      : {
          ...(type === "pr_wait"
            ? {
                complete_on_merge: false,
                pr_id: "",
                author: "",
                conditions: ["new_commit", "all_answered"],
              }
            : {}),
          interval_seconds: 60,
        },
  action:
    type === "pr_wait"
      ? { type: "return_task" }
      : {
          type: "create_task",
          child_definition: {
            title: "",
            description: "",
            config: emptyConfig(),
          },
        },
});
export const isSource = (task: Task | TaskCard) =>
  task.polling?.action.type === "create_task";
export type SourceKind = "review" | "feedback";
export function taskSourceKind(task: Task | TaskCard, source?: Task | TaskCard): SourceKind | undefined {
  const type = task.polling?.type;
  if (type === "pr_review_source") return "review";
  if (type === "pr_changes_source") return "feedback";
  if (task.source_key.startsWith("arcanum_review:")) return "review";
  if (task.source_key.startsWith("arcanum_changes:")) return "feedback";
  if (source?.polling?.type === "pr_review_source") return "review";
  if (source?.polling?.type === "pr_changes_source") return "feedback";
}
export const executionLabel = (task: Pick<Task, "execution">): string => {
  const status = task.execution?.last_seen_turn_status?.toLowerCase();
  const threadStatus = task.execution?.last_seen_thread_status?.toLowerCase() || "";
  if ([threadStatus, status].some(value => value?.includes("waitingonapproval"))) return "Waiting for permission";
  if ([threadStatus, status].some(value => value?.includes("waitingonuserinput") || value?.includes("waitingoninput"))) return "Waiting for input";
  if (
    status === "inprogress" ||
    status === "in_progress" ||
    status === "running"
  )
    return "Running";
  if (status === "completed") return "Completed";
  if (status === "failed" || status === "interrupted") return "Completed";
  return "";
};
export function pollingProblem(p?: Polling, child = false): string {
  if (!p) return "Add a polling configuration before moving to Polling.";
  if (p.type === "rules") {
    if (!p.config.rules?.length) return "Add at least one rule.";
    for (const rule of p.config.rules) {
      const problem = pollingProblem({ ...rule, mode: "once" }, child);
      if (problem) return problem;
      if (rule.action.type === "resume_task" && rule.action.column !== "todo") return "Prompt actions must move the task to TODO.";
      if (rule.action.type === "return_task" && !["inbox", "done"].includes(rule.action.column || "")) return "Choose Inbox or Done.";
    }
    return "";
  }
  if (
    !["pr_review_source", "pr_changes_source", "pr_wait", "cron", "release_prod"].includes(
      p.type,
    )
  )
    return "Choose a supported polling type.";
  if (!["once", "repeat"].includes(p.mode)) return "Choose a polling mode.";
  if (!["return_task", "resume_task", "create_task"].includes(p.action.type))
    return "Choose an action.";
  if (
    child &&
    (!["pr_wait", "cron"].includes(p.type) ||
      p.mode !== "once" ||
      !["return_task", "resume_task"].includes(p.action.type))
  )
    return "Child waiting settings must wait on one PR once.";
  if (p.config.condition_groups && !p.config.condition_groups.length) return "Select at least one event.";
  if (p.config.check_merge_failures && p.type !== "pr_changes_source")
    return "Merge check discovery requires a PR feedback source.";
  if (p.action.type === "create_task") {
    const policy = p.action.initial_launch;
    if (policy && !["manual", "trusted_authors", "auto", "none"].includes(policy.mode))
      return "Choose an initial launch policy.";
    if (policy?.mode === "trusted_authors" && p.type === "cron")
      return "Trusted authors require a PR source.";
    const d = p.action.child_definition;
    if (!d?.title.trim()) return "Enter the title for created tasks.";
    if (p.config.on_discovery !== "wait_for_event" && policy?.mode !== "none" && !d.config.initial_prompt.trim())
      return "Enter the prompt for created tasks.";
    if (p.config.on_discovery === "wait_for_event" &&
        d.polling?.type !== "pr_wait" && !d.polling?.config.rules?.some(rule => rule.type === "pr_wait"))
      return "Add a PR rule to wait for an event.";
    if (d.polling) {
      if (p.type === "cron" && d.polling.type === "pr_wait") {
        if (!/^[1-9]\d*$/.test(d.polling.config.pr_id || ""))
          return "Scheduled repeat work needs an explicit positive PR ID. Enter one or turn Repeat work off.";
        if (
          [d.polling.config.author].some((value) =>
            /\{\{|\}\}/.test(value || ""),
          )
        )
          return "Scheduled repeat work cannot use PR placeholders for the author. Enter a real author (or leave it blank), or turn Repeat work off.";
      }
      if (p.type === "cron" && d.polling.type === "rules") {
        for (const rule of d.polling.config.rules || []) if (rule.type === "pr_wait") {
          if (!/^[1-9]\d*$/.test(rule.config.pr_id || "")) return "Scheduled repeat work needs an explicit positive PR ID.";
          if (/\{\{|\}\}/.test(rule.config.author || "")) return "Scheduled repeat work cannot use PR placeholders for the author.";
        }
      }
      if (promptRules(d.polling).some(r => !r.action.prompt?.trim())) return "Enter a continuation prompt for repeat work.";
      const problem = pollingProblem(d.polling, true);
      if (problem) return problem;
      if (
        d.polling.action.type === "resume_task" &&
        !d.config.continuation_prompt.trim()
      )
        return "Enter a continuation prompt for repeat work.";
    }
  }
  if (p.type === "release_prod") {
    const delay = p.config.delay_minutes ?? -1;
    return Number.isInteger(delay) && delay >= 0 && delay <= 525600 ? "" : "Enter a whole number of minutes from 0 to 525600.";
  }
  if (p.type === "cron") {
    if (!p.config.cron?.trim() || !p.config.timezone?.trim())
      return "Enter a cron schedule and timezone.";
    if (!((p.mode === "repeat" && p.action.type === "create_task") || (p.mode === "once" && ["return_task", "resume_task"].includes(p.action.type)))) return "Choose a valid scheduled action.";
  } else {
    if (
      !p.config.interval_seconds ||
      p.config.interval_seconds < 10 ||
      p.config.interval_seconds > 86400
    )
      return "Enter a check interval between 10 and 86400 seconds.";
    if (p.type === "pr_wait") {
      if (
        p.mode !== "once" ||
        !["return_task", "resume_task"].includes(p.action.type)
      )
        return "PR waiting returns or resumes this task once.";
      if (
        !p.config.pr_id?.trim() ||
        (!/^[1-9]\d*$/.test(p.config.pr_id) &&
          !(child && p.config.pr_id === "{{pr_id}}"))
      )
        return "Enter the numeric PR ID.";
      if (!(p.config.condition_groups?.length || p.config.conditions?.length)) return "Select at least one condition.";
    } else if (p.mode !== "repeat" || p.action.type !== "create_task")
      return "PR sources use Repeat and Create task.";
  }
  return "";
}
export function pollingLabel(task: Task | TaskCard): string {
  if (!task.polling) return "No polling";
  if (task.column !== "polling") return "Configured · paused";
  if ("problem" in task.polling ? task.polling.problem : pollingProblem(task.polling)) return "Needs configuration";
  return task.polling.last_error ? "Waiting · check failed" : "Waiting";
}
export function arcanumReviewLink(raw: string): { href: string; id: string } | undefined {
  const href = safeExternalURL(raw);
  if (!href) return undefined;
  const url = new URL(href);
  if (url.username || url.password) return undefined;
  if (!["a.yandex-team.ru", "arcanum.yandex-team.ru"].includes(url.hostname)) return undefined;
  const match = url.pathname.match(/^\/reviews?\/([0-9]+)(?:\/|$)/);
  return match ? { href, id: match[1] } : undefined;
}

export function safeExternalURL(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    if (["http:", "https:"].includes(url.protocol)) return url.href;
  } catch {
    /* invalid link stays plain text */
  }
}
export const codexURL = (id: string) =>
  `codex://threads/${encodeURIComponent(id)}`;
export const formatTime = (raw?: string) =>
  raw
    ? new Date(raw).toLocaleString([], {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "—";

export function parseThreadID(raw: string): string {
  const value = raw.trim();
  if (!value.startsWith("codex:")) return value;
  try {
    const url = new URL(value);
    if (
      url.protocol === "codex:" &&
      url.hostname === "threads" &&
      url.pathname.split("/").filter(Boolean).length === 1
    )
      return decodeURIComponent(url.pathname.slice(1));
  } catch {}
  return "";
}

export function defaultRule(id = crypto.randomUUID()): PollingRule {
  return { id, title: "", type: "pr_wait", config: { pr_id: "", interval_seconds: 60, condition_groups: [["request_changes"], ["merge_checks_failed"]] }, action: { type: "return_task", column: "inbox" } };
}
export function asRules(p: Polling, prompt = ""): Polling {
  if (p.type === "rules") return p;
  const { complete_on_merge, ...config } = p.config;
  const rules: PollingRule[] = [{ id: "legacy-wait", type: p.type, config, action: { ...p.action, column: p.action.type === "resume_task" ? "todo" : "inbox", ...(p.action.type === "resume_task" ? { prompt: p.action.prompt ?? prompt } : {}) } }];
  if (complete_on_merge && p.type === "pr_wait") rules.push({ id: "merged", title: "PR merged → Done", type: "pr_wait", config: { pr_id: p.config.pr_id, interval_seconds: p.config.interval_seconds || 60, condition_groups: [["pr_merged"]] }, action: { type: "return_task", column: "done" } });
  return { type: "rules", mode: "once", config: { rules }, action: { type: "return_task" } };
}
export function promptRules(p?: Polling): PollingRule[] {
  return p?.type === "rules" ? (p.config.rules || []).filter(r => r.action.type === "resume_task") : [];
}

export function pollingLaunchRequiresChat(rule: PollingRule) {
  return !["pr_wait", "cron", "release_prod"].includes(rule.type);
}

export function newRules(): Polling { return { type: 'rules', mode: 'once', config: { rules: [defaultRule()] }, action: { type: 'return_task' } }; }
