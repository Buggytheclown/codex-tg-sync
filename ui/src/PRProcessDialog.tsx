import { Button, Dialog } from "@gravity-ui/uikit";
import { useEffect, useId, useRef, useState } from "react";

import { api } from "./api";
import { BoardInput, BoardTextArea, Feedback } from "./controls";
import { Field } from "./forms";

export type PRProcess = {
  id: string; version: number; kind: "custom" | "review"; name: string; chat_name: string; prompt: string;
};
type Catalog = { processes: PRProcess[]; review_prompt: string };
type Result = { existing: boolean; task_id: string; retryable?: boolean; request_id?: string; problem?: string };

export function PRProcessDialog({ pr, onClose, onOpenTask }: {
  pr: string; onClose: () => void; onOpenTask: (id: string) => Promise<void>;
}) {
  const heading = useId();
  const [catalog, setCatalog] = useState<Catalog>();
  const [managing, setManaging] = useState(false);
  const [draft, setDraft] = useState<PRProcess>();
  const [existing, setExisting] = useState<{ process: PRProcess; result: Result }>();
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const intent = useRef({ key: "", id: "" });
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    api<Catalog>("/v1/pr-processes").then(value => { if (active) setCatalog(value); })
      .catch(e => { if (active) setError(e.message); });
    return () => { active = false; };
  }, []);
  async function act(operation: () => Promise<void>) {
    if (locked.current) return;
    locked.current = true; setBusy(true); setError("");
    try { await operation(); } catch (e) { setError((e as Error).message); }
    finally { locked.current = false; setBusy(false); }
  }
  const reload = async () => { setCatalog(await api<Catalog>("/v1/pr-processes")); };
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
  function newProcess(review: boolean) {
    setError("");
    setDraft({ id: crypto.randomUUID(), version: 0, kind: review ? "review" : "custom", name: review ? "PR review" : "",
      chat_name: review ? "Ревью {{review_title}}" : "{{pr_title}}", prompt: review ? catalog!.review_prompt : "" });
  }
  return <Dialog open fullWidth maxWidth="s" modalClassName="board-modal" aria-labelledby={heading}
    hasCloseButton={!busy} disableOutsideClick={busy} disableEscapeKeyDown={busy}
    onOpenChange={open => { if (!open && !locked.current) onClose(); }}>
    <Dialog.Header as="h2" id={heading} caption={draft ? "Edit process" : managing ? "Configure PR processes" : `Run process for PR #${pr}`} />
    <Dialog.Body><div className="pr-process-content">
      {!catalog && !error && <span role="status">Loading processes…</span>}
      {catalog && (draft ? <form onSubmit={e => { e.preventDefault(); void act(async () => {
        const saved = await api<PRProcess>("/v1/pr-processes", "POST", draft);
        setCatalog({ ...catalog, processes: [...catalog.processes.filter(p => p.id !== saved.id), saved].sort((a,b) => a.name.localeCompare(b.name)) });
        setDraft(undefined);
      }); }}>
        <Field label="Menu name"><BoardInput required value={draft.name} onChange={e => setDraft({ ...draft, name: e.target.value })} /></Field>
        <Field label="Chat name"><BoardInput required value={draft.chat_name} onChange={e => setDraft({ ...draft, chat_name: e.target.value })} /></Field>
        <Field label="First prompt" hint="Variables: {{pr_id}}, {{pr_title}}, {{pr_url}}, {{review_title}}, {{author}}, {{login}}">
          <BoardTextArea required rows={4} value={draft.prompt} onChange={e => setDraft({ ...draft, prompt: e.target.value })} />
        </Field>
        <div className="connection-actions">
          {draft.version > 0 && <Button disabled={busy} view="flat-danger" onClick={() => void act(async () => {
            await api(`/v1/pr-processes/${draft.id}`, "DELETE", { version: draft.version });
            setCatalog({ ...catalog, processes: catalog.processes.filter(p => p.id !== draft.id) }); setDraft(undefined);
          })}>Remove from menu</Button>}
          <Button disabled={busy} onClick={() => { setDraft(undefined); setError(""); }}>Back</Button>
          <Button view="action" type="submit" disabled={busy}>Save</Button>
        </div>
      </form> : existing ? <>
        <p>A card for <strong>{existing.process.name}</strong> already exists in PR #{pr}.</p>
        {existing.result.problem && <Feedback>{existing.result.problem}</Feedback>}
        <div className="connection-actions">
          <Button disabled={busy} onClick={() => run(existing.process, existing.result.task_id)}>Start another run</Button>
          {existing.result.retryable && <Button disabled={busy} onClick={() => void act(async () => {
            await api(`/v1/pr-process-runs/${existing.result.task_id}/retry`, "POST", { request_id: existing.result.request_id });
            await onOpenTask(existing.result.task_id);
          })}>Retry this launch</Button>}
          <Button view="action" disabled={busy} onClick={() => void act(() => onOpenTask(existing.result.task_id))}>Open existing card</Button>
        </div>
      </> : <>
        {!catalog.processes.length && <p className="note">Add a process to run it on a PR.</p>}
        {catalog.processes.map(p => <Button key={p.id} disabled={busy} width="max" align="left" view="flat"
          onClick={() => managing ? setDraft({ ...p }) : run(p)}>{p.name}</Button>)}
        <div className="connection-actions">{managing ? <>
          <Button disabled={busy} onClick={() => setManaging(false)}>Back</Button>
          <Button disabled={busy} onClick={() => newProcess(true)}>Use PR review template</Button>
          <Button disabled={busy} view="action" onClick={() => newProcess(false)}>Add process</Button>
        </> : <Button disabled={busy} onClick={() => setManaging(true)}>Configure processes</Button>}</div>
      </>)}
      {busy && <span role="status">Working…</span>}
      {error && <Feedback actions={<Button size="s" disabled={busy} onClick={() => void act(async () => {
        await reload(); setDraft(undefined); setExisting(undefined);
      })}>{draft ? "Discard draft and refresh" : "Refresh list"}</Button>}>{error}</Feedback>}
    </div></Dialog.Body>
  </Dialog>;
}
