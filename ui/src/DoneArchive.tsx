import { Button } from "@gravity-ui/uikit";
import { Fragment, useEffect, useLayoutEffect, useState } from "react";
import { api } from "./api";
import { BoardInput, Feedback } from "./controls";
import { doneDay, doneDayLabel } from "./doneChronology";
import type { TaskCard } from "./model";
import { ticketLabel } from "./ticket";

export type DoneArchiveItem = {
  id: string;
  version: number;
  title: string;
  done_at?: string;
  ticket_url?: string;
  pr_id?: string;
};

export type DoneArchivePage = {
  items: DoneArchiveItem[];
  next_cursor?: string;
  has_archive: boolean;
};

type OpenItem = (item: DoneArchiveItem, trigger: HTMLButtonElement) => void;

function ArchiveResults({ query, activeVersions, selectedID, onOpen }: {
  query: string;
  activeVersions: ReadonlyMap<string, number>;
  selectedID: string;
  onOpen: OpenItem;
}) {
  const [request, setRequest] = useState({ cursor: "" });
  const [page, setPage] = useState<DoneArchivePage>({ items: [], has_archive: false });
  const [pending, setPending] = useState(true);
  const [error, setError] = useState("");

  const load = (cursor: string) => {
    setError("");
    setPending(true);
    setRequest({ cursor });
  };

  useEffect(() => {
    let current = true;
    const params = new URLSearchParams();
    if (query) params.set("q", query);
    if (request.cursor) params.set("cursor", request.cursor);
    const suffix = params.size ? `?${params}` : "";
    void api<DoneArchivePage>(`/v1/done-archive${suffix}`).then(next => {
      if (!current) return;
      setPage(previous => {
        const items = new Map((request.cursor ? previous.items : []).map(item => [item.id, item]));
        for (const item of next.items) {
          if ((items.get(item.id)?.version ?? -1) <= item.version) items.set(item.id, item);
        }
        return { ...next, items: [...items.values()] };
      });
      setPending(false);
    }).catch((failure: Error) => {
      if (!current) return;
      setError(failure.message);
      setPending(false);
    });
    return () => { current = false; };
  }, [query, request]);

  const rows = page.items.filter(item => (activeVersions.get(item.id) ?? -1) < item.version);
  return <div className="done-results">
    {rows.map((item, index) => {
      const day = doneDay(item.done_at);
      const ticket = item.ticket_url && ticketLabel(item.ticket_url);
      return <Fragment key={item.id}>
        {(index === 0 || day !== doneDay(rows[index - 1].done_at)) &&
          <h2 className="done-day">{doneDayLabel(day)}</h2>}
        <Button className="done-archive-row" type="button" view="outlined" selected={selectedID === item.id}
          onClick={event => onOpen(item, event.currentTarget)}>
          <span className="done-archive-row-content">
            <span>{item.title}</span>
            {(ticket || item.pr_id) && <span className="done-archive-refs">
              {ticket && <span>{ticket}</span>}
              {item.pr_id && <span>PR #{item.pr_id}</span>}
            </span>}
          </span>
        </Button>
      </Fragment>;
    })}
    {pending && <p className="note" role="status">Loading archive…</p>}
    {error && <Feedback actions={<Button type="button" onClick={() => load(request.cursor)}>Retry archive</Button>}>{error}</Feedback>}
    {!pending && !error && !rows.length && !page.next_cursor &&
      <p className="note">{query && page.has_archive ? "No matching Done cards." : "No completed cards."}</p>}
    {page.next_cursor && !error && <Button type="button" disabled={pending}
      onClick={() => load(page.next_cursor!)}>Load more</Button>}
  </div>;
}

export function DoneArchive({ active, selectedID, onOpen }: {
  active: TaskCard[];
  selectedID: string;
  onOpen: OpenItem;
}) {
  const [query, setQuery] = useState("");
  // Retain the newest active version seen while the archive is open. A late
  // page cannot restore an older Done row, even after another status change.
  const [activeVersions, setActiveVersions] = useState(() => new Map(active.map(card => [card.id, card.version])));
  useLayoutEffect(() => {
    setActiveVersions(previous => {
      let next = previous;
      for (const card of active) {
        if ((next.get(card.id) ?? -1) >= card.version) continue;
        if (next === previous) next = new Map(previous);
        next.set(card.id, card.version);
      }
      return next;
    });
  }, [active]);

  const search = query.trim();
  return <>
    <h1 className="done-archive-title">Done</h1>
    <BoardInput aria-label="Search Done" placeholder="Find a completed card…" hasClear
      value={query} onChange={event => setQuery(event.target.value)} />
    <ArchiveResults key={search} query={search} activeVersions={activeVersions} selectedID={selectedID} onOpen={onOpen} />
  </>;
}
