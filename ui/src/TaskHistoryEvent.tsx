import { Disclosure } from "@gravity-ui/uikit";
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
  pr_merged: "PR merged", polling_moved: "Polling triggered", polling_run_completed: "Polling run completed",
  thread_linked: "Chat attached by a launch", source_linked: "Source linked",
  legacy_pr_unlinked: "Legacy PR reference removed",
};

function fieldLabel(key: string) {
  return Object.hasOwn(fieldLabels, key) ? fieldLabels[key] : key.replaceAll("_", " ").replace(/^./, letter => letter.toUpperCase());
}

function pathLabel(path: string[]) {
  return path.filter(part => part !== "config" && part !== "rules").map(fieldLabel).join(" › ");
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

function HistoryValue({ value, field }: { value: unknown; field?: string }) {
  if (value === undefined) return <span className="note">Unknown</span>;
  if (value === null || value === "") return <span className="note">Empty</span>;
  if (Array.isArray(value)) return value.length ? <ul>{value.map((item, i) => <li key={i}><HistoryValue value={item} /></li>)}</ul> : <span className="note">Empty list</span>;
  if (typeof value === "object") return <dl className="history-object">{Object.entries(value).map(([key, item]) => (
    <div key={key}><dt>{fieldLabel(key)}</dt><dd><HistoryValue value={item} field={key} /></dd></div>
  ))}</dl>;
  let text = typeof value === "boolean" ? (value ? "Yes" : "No") : String(value);
  if (field === "priority" || field === "column") text = text === "todo" ? "TODO" : fieldLabel(text);
  return <pre>{text}</pre>;
}

export function TaskHistoryEvent({ event }: { event: TaskEvent }) {
  const changes = fieldChanges(event);
  const labels = changes.map(change => pathLabel(change.path));
  const fields = labels.length > 2 ? `${labels.length} fields changed` : labels.join(", ");
  const operation = Object.hasOwn(operationLabels, event.kind) ? operationLabels[event.kind] : "";
  const summary = operation ? `${operation} · ${fields}` : fields;
  return <div>
    <i aria-hidden="true" />
    {changes.length ? <Disclosure summary={summary}>
      <dl className="history-fields">
        {changes.map(({ path, before, after }, i) => <div key={i}>
          <dt>{labels[i]}</dt>
          <dd><dl className="history-values">
            <div><dt>Before</dt><dd><HistoryValue value={before} field={path.at(-1)} /></dd></div>
            <div><dt>After</dt><dd><HistoryValue value={after} field={path.at(-1)} /></dd></div>
          </dl></dd>
        </div>)}
      </dl>
    </Disclosure> : <strong>{event.kind.replaceAll("_", " ")}</strong>}
    <small><time dateTime={event.created_at} title={event.created_at}>{formatTime(event.created_at)}</time></small>
  </div>;
}
