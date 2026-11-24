import { Button, Disclosure } from "@gravity-ui/uikit";
import { cloneElement, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactElement } from "react";
import type { Polling, TaskConfig, ExecutionSettings, Task, TaskCard } from "./model";
import { defaultPolling, parseThreadID } from "./model";
import { CreateChat } from "./CreateChat";
import { BoardInput, BoardSelect, BoardTextArea, Feedback } from "./controls";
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
export function PromptFields({
  value,
  onChange,
}: {
  value: TaskConfig;
  onChange: (config: TaskConfig) => void;
}) {
  const update = (key: keyof TaskConfig, text: string) =>
    onChange({ ...value, [key]: text });
  return (
    <>
      <Field label="Initial prompt" hint="Used for the first launch request.">
        <BoardTextArea
          rows={5}
          value={value.initial_prompt}
          onChange={(e) => update("initial_prompt", e.target.value)}
          placeholder="What should Codex do?"
        />
      </Field>
      <Field
        label="Continuation prompt"
        hint="One prompt for resuming this same chat after a waiting condition."
      >
        <BoardTextArea
          rows={4}
          value={value.continuation_prompt}
          onChange={(e) => update("continuation_prompt", e.target.value)}
          placeholder="Check the new revision and follow up on the feedback."
        />
      </Field>
      <Disclosure className="form-section" summary="Execution settings">
        <ExecutionFields
          value={value.execution}
          onChange={(execution) => onChange({ ...value, execution })}
        />
      </Disclosure>
    </>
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
export function ExecutionFields({
  value,
  onChange,
}: {
  value: ExecutionSettings;
  onChange: (value: ExecutionSettings) => void;
}) {
  const execution = (key: keyof ExecutionSettings, text: string) =>
    onChange({ ...value, [key]: text });
  return (
    <div className="section-content">
      {" "}
      <Field label="Working directory">
        <BoardInput
          value={value.cwd}
          onChange={(e) => execution("cwd", e.target.value)}
          placeholder="Use daemon default"
        />
      </Field>
      <div className="field-pair">
        <Field label="Model">
          <BoardInput
            value={value.model}
            onChange={(e) => execution("model", e.target.value)}
            placeholder="Default"
          />
        </Field>
        <Field label="Reasoning">
          <BoardSelect
            value={value.reasoning_effort || ""}
            onChange={next => execution("reasoning_effort", next)}
            options={[{ value: "", label: "Default" }, ...["low", "medium", "high", "xhigh", "max"].map(value => ({ value, label: value }))]}
          />
        </Field>
      </div>
    </div>
  );
}

export function TaskChatForm({ task, busy, onLink, inline = false, onCancel, onSaved, submitLabel = "Link chat" }: { task: Task | TaskCard; busy: boolean; onLink: (threadID: string, version: number) => Promise<Task>; inline?: boolean; onCancel?: () => void; onSaved?: () => void; submitLabel?: string }) {
  const [baseline, setBaseline] = useState(task);
  const [chat, setChat] = useState(task.thread_id || "");
  const draft = useRef(chat);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [linking, setLinking] = useState(false);
  const blocked = busy || creating || linking;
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
      if (draft.current === chat) onSaved?.();
    } catch (err) { setError((err as Error).message); } finally {setLinking(false)}
  };
  const linkAction = <Button type="submit" disabled={blocked || !parseThreadID(chat)}>{submitLabel}</Button>;
  const cancelAction = inline && onCancel ? <Button type="button" disabled={blocked} onClick={onCancel}>Cancel</Button> : null;
  return <form onSubmit={(e) => void submit(e)}>
    <Field label={inline ? `Codex chat for ${task.title}` : "Codex chat"} hint="Paste an existing chat ID or codex://threads/ link.">
      <BoardInput required disabled={blocked} autoFocus={inline} value={chat} onChange={(e) => { draft.current = e.target.value; setChat(e.target.value); }} />
    </Field>
    {error && <Feedback role="alert" className="error-note">{error}</Feedback>}
    {stale && <Button type="button" disabled={blocked} onClick={() => { setBaseline(task); setChat(task.thread_id || ""); draft.current = task.thread_id || ""; setError(""); }}>Reload latest chat</Button>}
    {(task.card_type || "task") === "task"
      ? <CreateChat task={task} disabled={busy || linking || stale} onBusyChange={setCreating} leadingAction={linkAction} trailingAction={cancelAction} />
      : <div className="form-actions">{linkAction}{cancelAction}</div>}
  </form>;
}
