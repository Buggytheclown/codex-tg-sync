import { useEffect, useRef, useState } from "react";
import { api, APIError } from "./api";
import { labels, type Column, type TaskCard } from "./model";

type PreviewCard = { id: string; version: number; title: string; column: Column };

export function PRDoneDialog({ id, onClose, onMoved, onConflict }: {
  id: string;
  onClose: () => void;
  onMoved: (cards: TaskCard[]) => void;
  onConflict: () => void;
}) {
  const [cards, setCards] = useState<PreviewCard[]>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const path = `/v1/personal-prs/${id}/move-to-done`;

  useEffect(() => {
    const element = dialog.current;
    if (element?.showModal && !element.open) element.showModal();
    let active = true;
    void api<PreviewCard[]>(path).then(rows => { if (active) setCards(rows); }).catch(err => {
      if (active) setError(err.message);
    });
    return () => { active = false; };
  }, [path]);

  async function confirm() {
    if (busy || !cards?.length) return;
    setBusy(true);
    setError("");
    try {
      const moved = await api<TaskCard[]>(path, "POST", { cards: cards.map(({ id, version }) => ({ id, version })) });
      onMoved(moved);
      onClose();
    } catch (err) {
      if (err instanceof APIError && err.status === 409) {
        setCards(undefined);
        onConflict();
        try {
          setCards(await api<PreviewCard[]>(path));
          setError("The cards changed. Review the updated list.");
        } catch (reloadError) {
          setError((reloadError as Error).message);
        }
      } else {
        setError((err as Error).message);
      }
    } finally {
      setBusy(false);
    }
  }

  return <dialog ref={dialog} className="pr-done-dialog" aria-labelledby="pr-done-title"
    open={typeof HTMLDialogElement !== "undefined" && !HTMLDialogElement.prototype.showModal ? true : undefined}
    onCancel={event => { event.preventDefault(); if (!busy) onClose(); }}>
    <h2 id="pr-done-title">Move PR #{id} cards to Done</h2>
    {cards?.length ? <ul>{cards.map(card => <li key={card.id}>{card.title} <span>{labels[card.column]}</span></li>)}</ul>
      : cards ? <p>No open cards.</p> : !error && <p role="status">Loading cards…</p>}
    {error && <p role="alert" className="error-note">{error}</p>}
    <div className="form-actions">
      <button type="button" onClick={onClose} disabled={busy} autoFocus>Cancel</button>
      <button type="button" onClick={() => void confirm()} disabled={busy || !cards?.length}>Move to Done</button>
    </div>
  </dialog>;
}
