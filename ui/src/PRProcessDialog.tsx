import { Button, Dialog, Disclosure } from "@gravity-ui/uikit";
import { useEffect, useId, useRef, useState } from "react";

import { api, APIError } from "./api";
import { BoardInput, BoardTextArea, Feedback } from "./controls";
import { Field, WorkingDirectoryField } from "./forms";

type ExecutionOverrides = { cwd: string; model: string };
type InheritedValue = { value: string; source: string };

export type PRProcess = {
  id: string; version: number; kind: "custom" | "review"; name: string; chat_name: string; prompt: string;
  execution_overrides?: ExecutionOverrides;
};
export type PRProcessCatalog = {
  processes: PRProcess[];
  execution_defaults?: Partial<Record<PRProcess["kind"], {
    cwd?: InheritedValue;
    model?: InheritedValue;
    unavailable?: boolean;
  }>>;
};

const executionSources: Record<string, string> = {
  external_default: "External launch default",
  review_source: "PR review source",
  review_default: "Review default",
  codex_default: "Codex default",
};
const blankOverrides = { cwd: "", model: "" };

function inheritedHint(setting?: InheritedValue) {
  const origin = setting && executionSources[setting.source];
  if (!origin) return "Clear to inherit.";
  return setting.value ? `${origin} · ${setting.value}. Clear to inherit.` : `${origin}. Clear to inherit.`;
}

type Result = { existing: boolean; task_id: string; retryable?: boolean; request_id?: string; problem?: string };
export type PRProcessAction = { kind: "run"; process: PRProcess } | { kind: "configure"; catalog?: Promise<PRProcessCatalog> };
export async function listPRProcesses() {
  return api<PRProcessCatalog>("/v1/pr-processes");
}

export function PRProcessDialog({ pr, action, onClose, onOpenTask }: {
  pr: string; action: PRProcessAction; onClose: () => void; onOpenTask: (id: string) => Promise<void>;
}) {
  const heading = useId();
  const [catalog, setCatalog] = useState<PRProcessCatalog>();
  const [draft, setDraft] = useState<PRProcess>();
  const [existing, setExisting] = useState<{ process: PRProcess; result: Result }>();
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const started = useRef(false);
  const initialCatalog = useRef(action.kind === "configure" ? action.catalog : undefined);
  const intent = useRef({ key: "", id: "" });
  const [error, setError] = useState<Error>();
  const stale = action.kind === "run" && error instanceof APIError && (error.status === 404 || error.status === 409);
  useEffect(() => {
    if (action.kind === "run") {
      if (!started.current) {
        started.current = true;
        run(action.process);
      }
      return;
    }
    let active = true;
    initialCatalog.current ??= listPRProcesses();
    initialCatalog.current.then(value => { if (active) setCatalog(value); })
      .catch(e => { if (active) setError(e as Error); });
    return () => { active = false; };
  }, [action]);
  async function act(operation: () => Promise<void>) {
    if (locked.current) return;
    locked.current = true; setBusy(true); setError(undefined);
    try { await operation(); } catch (e) { setError(e as Error); }
    finally { locked.current = false; setBusy(false); }
  }
  function run(p: PRProcess, previous = "") {
    void act(async () => {
      const key = [pr, p.id, p.version, previous].join("/");
      if (intent.current.key !== key) intent.current = { key, id: crypto.randomUUID() };
      const result = await api<Result>(`/v1/personal-prs/${pr}/run-process`, "POST",
        { process_id: p.id, version: p.version, previous, intent: intent.current.id });
      if (result.existing) setExisting({ process: p, result });
      else await onOpenTask(result.task_id);
    });
  }
  function newProcess() {
    setError(undefined);
    setDraft({ id: crypto.randomUUID(), version: 0, kind: "custom", name: "",
      chat_name: "{{pr_title}}", prompt: "" });
  }
  const defaults = draft && catalog?.execution_defaults?.[draft.kind];
  const overrides = draft?.execution_overrides ?? blankOverrides;
  function setOverride(key: keyof ExecutionOverrides, value: string) {
    setDraft(current => current && ({
      ...current, execution_overrides: { ...blankOverrides, ...current.execution_overrides, [key]: value },
    }));
  }
  return <Dialog open fullWidth maxWidth="s" modalClassName="board-modal" aria-labelledby={heading}
    hasCloseButton={!busy} disableOutsideClick={busy} disableEscapeKeyDown={busy}
    onOpenChange={open => { if (!open && !locked.current) onClose(); }}>
    <Dialog.Header as="h2" id={heading} caption={draft ? "Edit process" : action.kind === "configure" ? "Configure PR processes" : `Run ${action.process.name} for PR #${pr}`} />
    <Dialog.Body><div className="pr-process-content">
      {action.kind === "configure" && !catalog && !error && <span role="status">Loading processes…</span>}
      {catalog && (draft ? <form onSubmit={e => { e.preventDefault(); void act(async () => {
        const saved = await api<PRProcess>("/v1/pr-processes", "POST", { ...draft, execution_overrides: overrides });
        setCatalog({ ...catalog, processes: [...catalog.processes.filter(p => p.id !== saved.id), saved].sort((a,b) => a.name.localeCompare(b.name)) });
        setDraft(undefined);
      }); }}>
        <Field label="Menu name"><BoardInput required value={draft.name} onChange={e => setDraft({ ...draft, name: e.target.value })} /></Field>
        <Field label="Chat name"><BoardInput required value={draft.chat_name} onChange={e => setDraft({ ...draft, chat_name: e.target.value })} /></Field>
        <Field label="First prompt" hint="Variables: {{pr_id}}, {{pr_title}}, {{pr_url}}, {{review_title}}, {{author}}, {{login}}">
          <BoardTextArea required rows={4} value={draft.prompt} onChange={e => setDraft({ ...draft, prompt: e.target.value })} />
        </Field>
        <Disclosure className="form-section" summary="Execution settings" keepMounted={false}>
          <div className="section-content pr-process-execution">
            {(!defaults || defaults.unavailable) && <p className="note" role="status">Inherited settings unavailable.</p>}
            <WorkingDirectoryField value={overrides.cwd} onChange={value => setOverride("cwd", value)}
              hint={inheritedHint(defaults?.cwd)} />
            <Field label="Model" hint={inheritedHint(defaults?.model)}>
              <BoardInput value={overrides.model} onChange={event => setOverride("model", event.target.value)}
                placeholder="Inherit model" />
            </Field>
          </div>
        </Disclosure>
        <div className="connection-actions">
          {draft.version > 0 && <Button disabled={busy} view="flat-danger" onClick={() => void act(async () => {
            await api(`/v1/pr-processes/${draft.id}`, "DELETE", { version: draft.version });
            setCatalog({ ...catalog, processes: catalog.processes.filter(p => p.id !== draft.id) }); setDraft(undefined);
          })}>Remove from menu</Button>}
          <Button disabled={busy} onClick={() => { setDraft(undefined); setError(undefined); }}>Back</Button>
          <Button view="action" type="submit" disabled={busy}>Save</Button>
        </div>
      </form> : <>
        {!catalog.processes.length && <p className="note">Add a process to run it on a PR.</p>}
        {catalog.processes.map(p => <Button key={p.id} disabled={busy} width="max" align="left" view="flat"
          onClick={() => setDraft({ ...p })}>{p.name}</Button>)}
        <div className="connection-actions"><Button disabled={busy} view="action" onClick={newProcess}>Add process</Button></div>
      </>)}
      {existing && <>
        <p>A card for <strong>{existing.process.name}</strong> already exists in PR #{pr}.</p>
        {existing.result.problem && <Feedback>{existing.result.problem}</Feedback>}
        <div className="connection-actions">
          <Button disabled={busy || stale} onClick={() => run(existing.process, existing.result.task_id)}>Start another run</Button>
          {existing.result.retryable && <Button disabled={busy || stale} onClick={() => void act(async () => {
            await api(`/v1/pr-process-runs/${existing.result.task_id}/retry`, "POST", { request_id: existing.result.request_id });
            await onOpenTask(existing.result.task_id);
          })}>Retry this launch</Button>}
          <Button view="action" disabled={busy} onClick={() => void act(() => onOpenTask(existing.result.task_id))}>Open existing card</Button>
        </div>
      </>}
      {busy && <span role="status">Working…</span>}
      {error && <Feedback actions={action.kind === "configure" ? <Button size="s" disabled={busy} onClick={() => void act(async () => {
        setCatalog(await listPRProcesses()); setDraft(undefined);
      })}>{draft ? "Discard draft and refresh" : "Refresh list"}</Button> : stale ?
        <Button size="s" disabled={busy} onClick={onClose}>Back to PR</Button> : !existing &&
        <Button size="s" disabled={busy} onClick={() => run(action.process)}>Retry launch</Button>}>
        {error.message}{stale && <p>Open the PR actions menu for the current process list.</p>}
      </Feedback>}
    </div></Dialog.Body>
  </Dialog>;
}
