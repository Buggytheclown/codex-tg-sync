import { useState } from "react";
import { Label, Link } from "@gravity-ui/uikit";
import CodePullRequest from "@gravity-ui/icons/CodePullRequest";
import { TicketControl } from "../TicketControl";
import FileText from "@gravity-ui/icons/FileText";
import { TaskChatDialog } from "../forms";
import { BoardSelect } from "../controls";
import { codexURL, columns, labels } from "../model";
import type { Column, Priority, Task, TaskCard } from "../model";
import { ScheduleIcon, ServiceIcon } from "../ServiceIcons";
import { ticketLabel } from "../ticket";
import "./compactRows.css";

const statusOptions = columns.map(value => ({ value, label: labels[value] }));
const prioritySigns = { high: "↑", normal: "—", low: "↓" };

type RowActions = {
  onSelect: () => void;
  onPriority: (value: Priority) => void;
  onStatus: (value: Column) => void;
  onTicket?: (url: string, version: number) => Promise<TaskCard>;
  onChat: (id: string, version: number) => Promise<Task>;
};
export function CompactRow({ sample, selected, aligned, busy = false, onSelect, onPriority, onStatus, onTicket, onChat }: {
  sample: TaskCard; selected: boolean; aligned: boolean; busy?: boolean;
} & RowActions) {
  const [linking, setLinking] = useState(false);
  const priority = sample.priority || "normal";
  const status = sample.column;
  const TypeIcon = sample.card_type === "pr" ? CodePullRequest : sample.card_type === "schedule" ? ScheduleIcon : FileText;
  const cron = sample.polling?.type === "cron" || sample.polling?.rules?.[0]?.type === "cron";
  const scheduled = sample.polling?.rules?.find(rule => rule.type === "cron")?.next_scheduled_at;
  const minutes = scheduled ? Math.ceil((Date.parse(scheduled) - Date.now()) / 60000) : undefined;
  const poll = cron && status === "polling" && minutes !== undefined && Number.isFinite(minutes)
    ? (minutes <= 0 ? "Cron due" : `Cron in ${minutes}m`) : cron ? "Cron" : "PR watch";
  const priorityField = <label className={`cr-priority ${priority}`} title={`Priority · ${priority}`}>
    <span aria-hidden="true">{prioritySigns[priority]}</span>
    <select aria-label={`Priority for ${sample.title}`} disabled={busy} value={priority} onChange={event => onPriority(event.target.value as Priority)}>
      <option value="high">↑ High</option><option value="normal">— Normal</option><option value="low">↓ Low</option>
    </select>
  </label>;
  const statusField = <div className={`cr-status ${status}`}><span className="column-dot" />
    <BoardSelect aria-label={`Status for ${sample.title}`} value={status} options={statusOptions} disabled={busy} onChange={onStatus} view="clear" />
  </div>;
  const title = <button className="cr-title" aria-pressed={selected} aria-label={`${sample.card_type} · ${sample.title}`} title={sample.title} onClick={onSelect}>
    <TypeIcon />
    <span>{sample.title}</span>
  </button>;
  const pollField = sample.polling ? <span className="cr-poll">
    <Label size="xs" theme={status === "polling" ? "warning" : "unknown"}>{poll}</Label>
  </span> : aligned ? <span className="cr-poll" aria-hidden="true" /> : null;
  const ticket = sample.ticket_url && <Link className="cr-ticket" href={sample.ticket_url}>
    <ServiceIcon service="tracker" />{ticketLabel(sample.ticket_url)}
  </Link>;
  const chatField = sample.thread_id ? <Link className="cr-chat" aria-label={`Открыть чат · ${sample.title}`} href={codexURL(sample.thread_id)}>
    <ServiceIcon service="codex" />
  </Link> : aligned && <button className="cr-chat cr-chat-empty codex-unlinked" aria-label={`Привязать чат · ${sample.title}`}
    disabled={busy} title="Привязать чат" onClick={() => setLinking(true)}>
    <ServiceIcon service="codex" className="codex-logo" /><span className="codex-add" aria-hidden="true">＋</span>
  </button>;
  return <div role="listitem" className={`cr-row${selected ? " cr-selected" : ""}`}>
    {aligned ? <>{chatField}{priorityField}<div className="cr-state-pair">{statusField}{pollField}</div>
      <div className="cr-subject"><div className="cr-ticket-cell">{onTicket
        ? <TicketControl task={sample} busy={busy} onSave={onTicket} />
        : <span className="cr-ticket-unavailable" role="img" aria-label="Tracker недоступен для PR-карточки" title="Tracker недоступен для PR-карточки">
          <ServiceIcon service="tracker" className="connection-empty-icon" />
        </span>}</div>{title}</div></> :
      <>{priorityField}{statusField}{title}{pollField}{ticket}{chatField}</>}
    {linking && <TaskChatDialog task={sample} busy={busy} onClose={() => setLinking(false)} onLink={onChat} />}
  </div>;
}
