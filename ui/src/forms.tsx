import { ConnectionDialog } from "./ConnectionDialog";
import { Button, Disclosure, Link } from "@gravity-ui/uikit";
import { cloneElement, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactElement, ReactNode } from "react";
import type { Polling, ExecutionSettings, Task, TaskCard } from "./model";
import { defaultPolling, parseThreadID } from "./model";
import { useCreateChat } from "./CreateChat";
import { BoardInput, BoardSelect, Feedback } from "./controls";
export function Field({
  label,
  children,
  hint,
  className = "",
}: {
  label: string;
  children: ReactElement<{ id?: string; "aria-describedby"?: string }>;
  hint?: string;
  className?: string;
}) {
  const id = useId();
  return (
    <div className={`field ${className}`}>
      <label htmlFor={id}>{label}</label>
      {cloneElement(children, {
        id,
        "aria-describedby": hint ? `${id}-hint` : undefined,
      })}
      {hint && <small id={`${id}-hint`}>{hint}</small>}
    </div>
  );
}
export function SourceFields({ value, onChange }: { value: Polling; onChange: (p: Polling) => void }) {
  const cfg = (key: string, v: unknown) => onChange({ ...value, config: { ...value.config, [key]: v } });
  const changeType = (type: string) => {
    const next = defaultPolling(type);
    onChange({ ...next, action: {
      ...next.action, column: value.action.column,
      child_definition: value.action.child_definition,
      initial_launch: type === "cron" && value.action.initial_launch?.mode === "trusted_authors"
        ? { mode: "manual" } : value.action.initial_launch,
    } });
  };
  return <div className="source-fields">
    <BoardSelect label="Event source" value={value.type === 'cron' ? 'cron' : 'pr'} options={[{ value: 'pr', label: 'Arcanum PR' }, { value: 'cron', label: 'Cron schedule' }]} onChange={source => changeType(source === 'cron' ? 'cron' : 'pr_changes_source')} />
    {value.type !== 'cron' && <><BoardSelect label="PR selection" value={value.type} options={[{ value: 'pr_changes_source', label: 'PRs I authored' }, { value: 'pr_review_source', label: 'Assigned reviews' }]} onChange={changeType} /><p className="note">{value.type === 'pr_changes_source' ? 'Open PRs where you are the author.' : 'PRs where you are assigned as reviewer.'}</p></>}
    {value.type === "cron" ? <>
      <Field label="Cron schedule" className="polling-cron" hint="Daily or one weekday (0–6), for example 0 9 * * 1."><BoardInput required value={value.config.cron || ""} onChange={e => cfg("cron", e.target.value)} placeholder="0 9 * * 1" /></Field>
      <Field label="Timezone" className="polling-timezone"><BoardInput required value={value.config.timezone || ""} onChange={e => cfg("timezone", e.target.value)} placeholder="Europe/Paris" /></Field>
      <Field label="Maximum lateness" className="polling-lateness" hint="Optional. Skip an occurrence older than this duration."><BoardInput value={value.config.max_lateness || ""} onChange={e => cfg("max_lateness", e.target.value)} placeholder="5m" /></Field>
    </> : <Field label="Arcanum refresh" className="polling-interval"><p>PR status: 30 seconds · comments and checks: 5 minutes when needed · metadata fallback: 10 minutes when needed.</p></Field>}
  </div>;
}
function WorkingDirectoryField({ value, onChange, hint }: {
  value: string;
  onChange: (value: string) => void;
  hint?: string;
}) {
  return <Field label="Working directory" hint={hint}>
    <BoardInput value={value} onChange={event => onChange(event.target.value)} placeholder="Inherit working directory" />
  </Field>;
}

export type ExecutionFieldValues = Pick<ExecutionSettings, "cwd" | "model" | "reasoning_effort">;

const reasoningOptions = [
  { value: "", label: "Default" },
  ...["low", "medium", "high", "xhigh", "max"].map(value => ({ value, label: value })),
];

export function ExecutionSettingsSection<T extends ExecutionFieldValues>({ value, onChange, hints, children }: {
  value: T;
  onChange: (value: T) => void;
  hints?: Partial<Record<keyof ExecutionFieldValues, string>>;
  children?: ReactNode;
}) {
  const update = (key: keyof ExecutionFieldValues, text: string) => onChange({ ...value, [key]: text });
  return <Disclosure className="form-section" summary="Execution settings" keepMounted={false}>
    <div className="section-content execution-settings-fields">
      {children}
      <WorkingDirectoryField value={value.cwd} onChange={cwd => update("cwd", cwd)} hint={hints?.cwd} />
      <div className="field-pair">
        <Field label="Model" hint={hints?.model}>
          <BoardInput value={value.model} onChange={event => update("model", event.target.value)} placeholder="Default" />
        </Field>
        <Field label="Reasoning" hint={hints?.reasoning_effort}>
          <BoardSelect size="m" value={value.reasoning_effort} onChange={effort => update("reasoning_effort", effort)}
            options={reasoningOptions} />
        </Field>
      </div>
    </div>
  </Disclosure>;
}

export function TaskChatDialog({ task, busy, onLink, onClose, submitLabel = "Link chat" }: {
  task: Task | TaskCard; busy: boolean; onLink: (threadID: string, version: number) => Promise<Task>;
  onClose: () => void; submitLabel?: string;
}) {
  const [baseline, setBaseline] = useState(task);
  const [chat, setChat] = useState(task.thread_id || "");
  const draft = useRef(chat);
  const [error, setError] = useState("");
  const creation = useCreateChat(task);
  const [linking, setLinking] = useState(false);
  const blocked = busy || creation.busy || linking;
  useEffect(() => {
    if (task.version > baseline.version && task.thread_id === baseline.thread_id) setBaseline(task);
  }, [task, baseline]);
  const stale = task.version !== baseline.version || task.thread_id !== baseline.thread_id;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (blocked) return;
    if (stale) { setError("The chat binding changed. Reload latest chat before saving; your draft is preserved."); return; }
    const threadID = parseThreadID(chat);
    if (!threadID) { setError("Enter a Codex chat ID or codex://threads/ link."); return; }
    setError("");
    setLinking(true);
    try {
      const saved = await onLink(threadID, baseline.version);
      if (saved.thread_id !== threadID) { setError("The chat binding changed after saving. Reload latest chat before saving again."); return; }
      setBaseline(saved);
      if (draft.current === chat) onClose();
    } catch (err) { setError((err as Error).message); } finally {setLinking(false)}
  };
  const canCreate = !task.thread_id && (task.card_type || "task") === "task";
  const createLabel = creation.busy ? "Creating chat…" : creation.result?.state === "created" ? "Retry chat setup" : "Create chat";
  return <ConnectionDialog title={task.thread_id ? "Edit chat" : "Link chat"} taskTitle={task.title} busy={blocked}
    onClose={onClose} onSubmit={submit} submitLabel={submitLabel} submitDisabled={!parseThreadID(chat)}
    secondaryAction={canCreate && <Button type="button" disabled={blocked || stale} onClick={() => void creation.create()}>{createLabel}</Button>}>
    <Field label="Chat ID or link">
      <BoardInput required disabled={blocked} placeholder="codex://threads/…" value={chat} onChange={(e) => { draft.current = e.target.value; setChat(e.target.value); }} />
    </Field>
    {error && <Feedback role="alert" className="error-note">{error}</Feedback>}
    {stale && <Button type="button" disabled={blocked} onClick={() => { setBaseline(task); setChat(task.thread_id || ""); draft.current = task.thread_id || ""; setError(""); }}>Reload latest chat</Button>}
    {creation.result?.thread_id && <Link href={`codex://threads/${encodeURIComponent(creation.result.thread_id)}`}>Open in Codex</Link>}
    {(creation.error || creation.result?.error) && <Feedback className="error-note">
      {creation.error || creation.result?.error}{creation.result?.thread_id && ` · ${creation.result.thread_id}`}
    </Feedback>}
  </ConnectionDialog>;
}
