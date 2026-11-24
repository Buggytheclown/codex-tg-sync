import { Alert, Dialog } from "@gravity-ui/uikit";
import { useEffect, useId, useRef, useState } from "react";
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
  const confirming = useRef(false);
  const titleID = useId();
  const path = `/v1/personal-prs/${id}/move-to-done`;

  useEffect(() => {
    let active = true;
    void api<PreviewCard[]>(path).then(rows => { if (active) setCards(rows); }).catch(err => {
      if (active) setError(err.message);
    });
    return () => { active = false; };
  }, [path]);

  async function confirm() {
    if (confirming.current || !cards?.length) return;
    confirming.current = true;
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
      confirming.current = false;
      setBusy(false);
    }
  }

  return <Dialog open className="pr-done-dialog" modalClassName="board-done-modal"
    aria-labelledby={titleID} hasCloseButton={false} disableOutsideClick disableEscapeKeyDown={busy}
    initialFocus="cancel" maxWidth="s"
    onOpenChange={open => { if (!open && !confirming.current) onClose(); }}>
    <Dialog.Header as="h2" id={titleID} caption={`Move PR #${id} cards to Done`} />
    <Dialog.Body>
      {cards?.length ? <ul>{cards.map(card => <li key={card.id}>{card.title} <span>{labels[card.column]}</span></li>)}</ul>
        : cards ? <p>No open cards.</p> : !error && <p role="status">Loading cards…</p>}
      {error && <div role="alert"><Alert theme="danger" message={error} /></div>}
    </Dialog.Body>
    <Dialog.Footer textButtonCancel="Cancel" textButtonApply="Move to Done"
      onClickButtonCancel={onClose} onClickButtonApply={() => void confirm()}
      propsButtonCancel={{ disabled: busy }} propsButtonApply={{ disabled: busy || !cards?.length }} />
  </Dialog>;
}
