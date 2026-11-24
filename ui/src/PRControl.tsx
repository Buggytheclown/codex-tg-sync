import { Button, Link } from "@gravity-ui/uikit";
import { useEffect, useRef, useState } from "react";
import type { FormEvent, MouseEvent } from "react";
import type { TaskCard } from "./model";
import { arcanumReviewLink, effectivePRID } from "./model";
import { ConnectionDialog } from "./ConnectionDialog";
import { Field } from "./forms";
import { EditIcon, ServiceIcon } from "./ServiceIcons";
import { BoardInput, Feedback } from "./controls";

type PRTask = Pick<TaskCard, "id" | "title" | "version" | "source_url" | "card_type" | "arcanum_pr_id" | "linked_pr_id">;
type SavePR = (url: string, version: number) => Promise<PRTask>;

function prURL(task: PRTask) {
  const id = effectivePRID(task);
  return id ? `https://a.yandex-team.ru/review/${id}` : "";
}

function normalizePR(value: string): string | undefined {
  const text = value.trim();
  if (!text) return "";
  const id = text.match(/^#?([1-9]\d*)$/)?.[1];
  if (id) return `https://a.yandex-team.ru/review/${id}`;
  const pr = arcanumReviewLink(text);
  return pr && /^[1-9]\d*$/.test(pr.id) ? `https://a.yandex-team.ru/review/${pr.id}` : undefined;
}

export function PRControl({ task, busy, onSave }: { task: PRTask; busy: boolean; onSave?: SavePR }) {
  const [editing, setEditing] = useState(false);
  const pr = arcanumReviewLink(prURL(task));
  // Open before the form's autofocus blurs Overview. Its save feedback may
  // move this button between pointer down and click if focus moves earlier.
  const preserveFocus = (e: MouseEvent<HTMLButtonElement>) => { if (e.button === 0) e.preventDefault(); };
  return <div className="ticket-control pr-control">
    <div className="ticket-actions">
      {pr ? <>
        <Link className="card-footer-link source-pr-link" aria-label={`Arcanum PR #${pr.id}`} href={pr.href} title={`Arcanum PR #${pr.id}`} target="_blank" rel="noreferrer" draggable={false}>
          <ServiceIcon service="arcanum" className="ticket-brand" /><span>#{pr.id}</span>
        </Link>
        {onSave && <Button view="flat" size="s" className="card-footer-link ticket-edit" type="button" aria-haspopup="dialog" aria-label="Edit PR" title="Edit PR" aria-expanded={editing} disabled={busy || !onSave} onMouseDown={preserveFocus} onClick={e => { e.currentTarget.focus({ preventScroll: true }); setEditing(true); }}><EditIcon /></Button>}
      </> : <Button view="flat" size="s" className="connection-empty" type="button" aria-haspopup="dialog" title="Add PR" aria-expanded={editing} disabled={busy || !onSave} onMouseDown={preserveFocus} onClick={e => { e.currentTarget.focus({ preventScroll: true }); setEditing(true); }}><Button.Icon><ServiceIcon service="arcanum" className="connection-empty-icon" /></Button.Icon>Add PR</Button>}
    </div>
    {editing && onSave && <PRForm task={task} busy={busy} onSave={onSave} onClose={() => setEditing(false)} />}
  </div>;
}

function PRForm({ task, busy, onSave, onClose }: { task: PRTask; busy: boolean; onSave: SavePR; onClose: () => void }) {
  const [baseline, setBaseline] = useState(task);
  const [value, setValue] = useState(prURL(task));
  const draft = useRef(value);
  const [saving, setSaving] = useState(false);
  const blocked = busy || saving;
  const [error, setError] = useState("");
  useEffect(() => {
    if (task.version > baseline.version && prURL(task) === prURL(baseline)) setBaseline(task);
  }, [task, baseline]);
  const stale = baseline.version !== task.version || prURL(baseline) !== prURL(task);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (blocked) return;
    if (stale) { setError("The PR changed. Reload latest PR before saving; your draft is preserved."); return; }
    const submitted = normalizePR(value);
    if (submitted === undefined || task.card_type === "pr" && !submitted) { setError("Enter a positive PR ID or an Arcanum review URL without credentials."); return; }
    setError("");
    setSaving(true);
    try {
      const saved = await onSave(submitted, baseline.version);
      if (prURL(saved) !== submitted) {
        setBaseline(saved);
        setError("The PR changed after saving. Reload latest PR before saving again.");
        return;
      }
      setBaseline(saved);
      if (draft.current === value) onClose();
    } catch (err) { setError((err as Error).message); } finally { setSaving(false); }
  };
  return <ConnectionDialog title={prURL(baseline) ? "Edit PR" : "Add PR"} taskTitle={task.title} busy={blocked} onClose={onClose} onSubmit={submit}>
    <Field label="PR ID or URL" hint={task.card_type === "pr" ? "PR ID or Arcanum review link." : "PR ID or Arcanum review link. Clear to remove the link."}>
      <BoardInput type="text" value={value} onChange={e => { draft.current = e.target.value; setValue(e.target.value); }} />
    </Field>
    {stale && <Button type="button" disabled={blocked} onClick={() => { setBaseline(task); setValue(prURL(task)); draft.current = prURL(task); setError(""); }}>Reload latest PR</Button>}
    {error && <Feedback role="alert" className="error-note">{error}</Feedback>}
    <div className="form-actions">
      <Button view="action" type="submit" disabled={blocked}>Save PR</Button>
      <Button type="button" disabled={blocked} onClick={onClose}>Cancel</Button>
    </div>
  </ConnectionDialog>;
}
