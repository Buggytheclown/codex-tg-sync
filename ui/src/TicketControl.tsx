import { Button, Link } from "@gravity-ui/uikit";
import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import type { TaskCard } from "./model";
import { safeExternalURL } from "./model";
import { ConnectionDialog } from "./ConnectionDialog";
import { Field } from "./forms";
import { normalizeTicketInput, ticketLabel } from "./ticket";
import { EditIcon, ServiceIcon } from "./ServiceIcons";
import { BoardInput, Feedback } from "./controls";

type TicketTask = Pick<TaskCard, "id" | "title" | "version" | "ticket_url">;
type SaveTicket = (url: string, version: number) => Promise<TaskCard>;

export function TicketControl({ task, busy, onSave, onEditingChange }: {
  task: TicketTask;
  busy: boolean;
  onSave: SaveTicket;
  onEditingChange?: (open: boolean) => void;
}) {
  const [editing, setEditing] = useState(false);
  const url = task.ticket_url || "";
  const href = safeExternalURL(url);
  const openEditor = (open: boolean) => {
    setEditing(open);
    onEditingChange?.(open);
  };
  return <div className="ticket-control">
    <div className="ticket-actions">
      {href ? <>
        <Link className="card-footer-link" href={href} target="_blank" rel="noreferrer" draggable={false} title={url}>
          <ServiceIcon service="tracker" className="ticket-brand" /><span>{ticketLabel(url)}</span>
        </Link>
        <Button view="flat" size="s" className="card-footer-link ticket-edit" type="button" aria-haspopup="dialog" aria-label="Edit ticket" title="Edit ticket" disabled={busy} onClick={() => openEditor(true)}><EditIcon /></Button>
      </> : <Button view="flat" size="s" className="connection-empty" type="button" aria-haspopup="dialog" disabled={busy} onClick={() => openEditor(true)}><Button.Icon><ServiceIcon service="tracker" className="connection-empty-icon" /></Button.Icon>{url ? "Edit ticket" : "Add ticket"}</Button>}
    </div>
    {editing && <TicketForm task={task} busy={busy} onSave={onSave} onClose={() => openEditor(false)} />}
  </div>;
}

function TicketForm({ task, busy, onSave, onClose }: {
  task: TicketTask;
  busy: boolean;
  onSave: SaveTicket;
  onClose: () => void;
}) {
  const [baseline, setBaseline] = useState(task);
  const [value, setValue] = useState(task.ticket_url || "");
  const draft = useRef(value);
  const [saving, setSaving] = useState(false);
  const blocked = busy || saving;
  const [error, setError] = useState("");
  useEffect(() => {
    if (task.version > baseline.version && (task.ticket_url || "") === (baseline.ticket_url || "")) setBaseline(task);
  }, [task, baseline]);
  const stale = baseline.version !== task.version || (baseline.ticket_url || "") !== (task.ticket_url || "");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (blocked) return;
    if (stale) { setError("The ticket changed. Reload latest ticket before saving; your draft is preserved."); return; }
    const submitted = normalizeTicketInput(value);
    if (submitted === undefined) { setError("Enter an issue key or an absolute HTTP or HTTPS ticket URL without credentials."); return; }
    setError("");
    setSaving(true);
    try {
      const saved = await onSave(submitted, baseline.version);
      if (saved.version > baseline.version + 1 && (saved.ticket_url || "") !== submitted) {
        setBaseline({ ...baseline, ticket_url: submitted, version: baseline.version + 1 });
        setError("The ticket changed after saving. Reload latest ticket before saving again.");
        return;
      }
      setBaseline(saved);
      // Keep input typed while the request was in flight.
      if (draft.current === value) onClose();
    } catch (err) { setError((err as Error).message); } finally { setSaving(false); }
  };
  return <ConnectionDialog title={baseline.ticket_url ? "Edit ticket" : "Add ticket"} taskTitle={task.title} busy={blocked} onClose={onClose} onSubmit={submit}>
    <Field label="Ticket URL" hint="Full HTTP(S) URL or issue key, e.g. TASK-123. Clear to remove the ticket.">
      <BoardInput type="text" value={value} onChange={(e) => { draft.current = e.target.value; setValue(e.target.value); }} />
    </Field>
    {stale && <Button type="button" disabled={blocked} onClick={() => {
      setBaseline(task); setValue(task.ticket_url || ""); draft.current = task.ticket_url || ""; setError("");
    }}>Reload latest ticket</Button>}
    {error && <Feedback role="alert" className="error-note">{error}</Feedback>}
    <div className="form-actions">
      <Button view="action" type="submit" disabled={blocked}>Save ticket</Button>
      <Button type="button" disabled={blocked} onClick={onClose}>Cancel</Button>
    </div>
  </ConnectionDialog>;
}
