import { formatTime } from "./model";
import type { TaskEvent } from "./model";

type Change = { path: string[]; before?: unknown; after?: unknown };

const fieldLabels: Record<string, string> = {
  column: "Status", ticket_url: "Tracker ticket", pr: "Linked PR", pr_id: "PR ID",
  thread_id: "Codex chat", source_url: "Source URL", cwd: "Working directory",
  source_task_id: "Created by source",
  reasoning_effort: "Reasoning", execution: "Execution settings", polling: "Polling",
  initial_launch: "Initial launch", auto_start: "Auto start", child_definition: "New task",
  delay_minutes: "Minutes after production", condition_groups: "Conditions",
  continuation_prompt: "Default continuation prompt", cron: "Cron schedule",
};

const operationLabels: Record<string, string> = {
  created: "Card created", edited: "Card updated", moved: "Status changed", reordered: "Card reordered",
  priority_changed: "Priority changed", ticket_link_changed: "Ticket link updated", pr_link_changed: "PR link updated",
  polling_configured: "Polling settings updated", polling_event: "Polling event received", chat_linked: "Chat linked",
  pr_merged: "PR merged", polling_moved: "Polling triggered", polling_run_completed: "Polling run completed",
  thread_linked: "Chat attached by a launch", source_linked: "Source linked",
  legacy_pr_unlinked: "Legacy PR reference removed",
};

function fieldLabel(key: string) {
  return Object.hasOwn(fieldLabels, key) ? fieldLabels[key] : key.replaceAll("_", " ").replace(/^./, letter => letter.toUpperCase());
}

function fieldChanges(event: TaskEvent): Change[] {
  const payload = event.payload;
  if (!payload || typeof payload !== "object") return [];
  const data = payload as Record<string, unknown>;
  if (Array.isArray(data.changes)) return data.changes.filter((change): change is Change =>
    Array.isArray(change?.path) && change.path.length > 0 && change.path.every((part: unknown) => typeof part === "string"));

  if (event.kind === "legacy_pr_unlinked" && typeof data.source_url === "string") {
    return [{ path: ["source_url"], before: data.source_url, after: "" }];
  }
  if (event.kind === "legacy_tracker_unlinked" && typeof data.ticket_url === "string") {
    return [{ path: ["ticket_url"], before: data.ticket_url, after: "" }];
  }

  const legacy: Record<string, [string, unknown, unknown]> = {
    moved: ["column", data.from, data.to],
    pr_merged: ["column", undefined, data.status === "merged" ? "done" : undefined],
    polling_run_completed: ["column", data.from, data.to],
    priority_changed: ["priority", undefined, data.priority],
    ticket_link_changed: ["ticket_url", undefined, data.ticket_url],
    pr_link_changed: ["pr", data.from, data.to],
    chat_linked: ["thread_id", data.previous_thread_id, data.thread_id],
    thread_linked: ["thread_id", undefined, data.thread_id],
  };
  if (!Object.hasOwn(legacy, event.kind)) return [];
  const [field, before, after] = legacy[event.kind];
  return before === after ? [] : [{ path: [field], before, after }];
}

function valueText(value: unknown, field?: string) {
  if (value === undefined) return "Unknown";
  if (value === null || value === "") return "Empty";
  const text = typeof value === "boolean" ? (value ? "Yes" : "No") : String(value);
  return field === "priority" || field === "column" ? (text === "todo" ? "TODO" : fieldLabel(text)) : text;
}

function HistoryValue({ value, field }: { value: unknown; field?: string }) {
  if (Array.isArray(value)) return value.length ? <ul>{value.map((item, i) => <li key={i}><HistoryValue value={item} /></li>)}</ul> : <span className="note">Empty list</span>;
  if (value && typeof value === "object") {
    const entries = Object.entries(value);
    return entries.length ? <dl className="history-object">{entries.map(([key, item]) => (
      <div key={key}><dt>{fieldLabel(key)}</dt><dd><HistoryValue value={item} field={key} /></dd></div>
    ))}</dl> : <span className="note">Empty settings</span>;
  }
  return <pre>{valueText(value, field)}</pre>;
}

function isBlockValue(value: unknown) {
  return (value !== null && typeof value === "object") || (typeof value === "string" && (value.length > 72 || /[\r\n]/.test(value)));
}

function HistoryChange({ path, before, after }: Change) {
  const field = path.at(-1)!;
  const label = fieldLabel(field);
  const context = path.slice(0, -1).filter(part => part !== "config" && part !== "rules").map(fieldLabel).join(" › ");
  const block = isBlockValue(before) || isBlockValue(after);
  return <div className={`history-change${block ? " history-change-wide" : ""}`}>
    <dt>{label}{context && <small>{context}</small>}</dt>
    {block ? <dd>
      <dl className="history-values">
        <div><dt>Before</dt><dd><HistoryValue value={before} field={field} /></dd></div>
        <div><dt>After</dt><dd><HistoryValue value={after} field={field} /></dd></div>
      </dl>
    </dd> : <dd className="history-delta">
      <span><span className="row-sr-only">Before: </span><del data-missing={before == null || before === ""}>{valueText(before, field)}</del></span>
      <span className="history-arrow" aria-hidden="true">→</span>
      <span><span className="row-sr-only">After: </span><ins data-missing={after == null || after === ""}>{valueText(after, field)}</ins></span>
    </dd>}
  </div>;
}

export function TaskHistoryEvent({ event }: { event: TaskEvent }) {
  const changes = fieldChanges(event);
  const operation = Object.hasOwn(operationLabels, event.kind) ? operationLabels[event.kind] : fieldLabel(event.kind);
  return <li className="history-event">
    <div className="history-event-header">
      <strong>{operation}</strong>
      <time dateTime={event.created_at} title={event.created_at}>{formatTime(event.created_at)}</time>
    </div>
    {changes.length > 0 && <dl className="history-fields">
      {changes.map((change, i) => <HistoryChange key={i} {...change} />)}
    </dl>}
  </li>;
}
