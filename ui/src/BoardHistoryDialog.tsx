import { Button, Dialog } from "@gravity-ui/uikit";
import { useEffect, useId, useState } from "react";
import { api, APIError } from "./api";
import { BoardSelect, Feedback } from "./controls";
import { historyOperation, historyOperationKinds, TaskHistoryEvent } from "./TaskHistoryEvent";
import type { BoardHistoryPage } from "./model";

const filters = [
  { value: "", label: "All events" },
  { value: "created", label: "Creations" },
  { value: "status", label: "Status changes" },
  ...historyOperationKinds.filter(value => value !== "created" && value !== "moved")
    .map(value => ({ value, label: historyOperation(value) })),
];

function HistoryResults({ filter, onOpenTask }: { filter: string; onOpenTask: (id: string) => void }) {
  const [request, setRequest] = useState({ cursor: "" });
  const [page, setPage] = useState<BoardHistoryPage>({ items: [] });
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState<{ message: string; reset: boolean }>();
  const load = (cursor: string) => {
    setBusy(true);
    setError(undefined);
    setRequest({ cursor });
  };

  useEffect(() => {
    let current = true;
    const query = new URLSearchParams({ type: filter, cursor: request.cursor });
    void api<BoardHistoryPage>(`/v1/board-history?${query}`).then(next => {
      if (!current) return;
      setPage(previous => ({
        items: request.cursor ? [...previous.items, ...next.items] : next.items,
        next_cursor: next.next_cursor,
      }));
      setBusy(false);
    }).catch((err: Error) => {
      if (!current) return;
      setError({ message: err.message, reset: !!request.cursor && err instanceof APIError && err.status === 400 });
      setBusy(false);
    });
    return () => { current = false; };
  }, [filter, request]);

  return <>
    {!!page.items.length && <ol className="history-timeline" role="list" aria-label="Board events">
      {page.items.map(item => <TaskHistoryEvent key={item.id} event={item} boardItem={item} onOpenTask={onOpenTask} />)}
    </ol>}
    {busy && <p role="status" className="note">Loading history…</p>}
    {!busy && !error && !page.items.length && <p className="note">No matching events.</p>}
    {error && <Feedback actions={<Button type="button" onClick={() => load(error.reset ? "" : request.cursor)}>
      {error.reset ? "Reload history" : "Retry history"}
    </Button>}>{error.message}</Feedback>}
    {page.next_cursor && !error && <Button type="button" disabled={busy} onClick={() => load(page.next_cursor!)}>
      Load more
    </Button>}
  </>;
}

export function BoardHistoryDialog({ onClose, onOpenTask }: { onClose: () => void; onOpenTask: (id: string) => void }) {
  const titleID = useId();
  const [filter, setFilter] = useState("");
  return <Dialog open fullWidth aria-labelledby={titleID} modalClassName="board-modal" maxWidth="m"
    onOpenChange={open => { if (!open) onClose(); }}>
    <Dialog.Header as="h2" id={titleID} caption="Board history" />
    <Dialog.Body>
      <BoardSelect value={filter} label="Event type" options={filters} onChange={setFilter} />
      <HistoryResults key={filter} filter={filter} onOpenTask={onOpenTask} />
    </Dialog.Body>
  </Dialog>;
}
