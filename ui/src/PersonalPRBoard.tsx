import { arcanumReviewLink, effectivePRID, type TaskCard } from "./model";
import { ArcStatusBadge } from "./PRStatusBadge";

const prBoardOptions = [
  { value: "outgoing", label: "Outgoing" },
  { value: "assigned", label: "Assigned" },
  { value: "unlinked", label: "w/o PRs" },
] as const;
export type PRBoardFilter = typeof prBoardOptions[number]["value"];
export const allPRBoardFilters = prBoardOptions.map(option => option.value);

export function PRBoardFilters({ enabled, onToggle, disabled }: {
  enabled: readonly PRBoardFilter[];
  onToggle: (filter: PRBoardFilter) => void;
  disabled: boolean;
}) {
  return <div className="pr-filters" role="group" aria-label="PR filter">
    {prBoardOptions.map(({ value, label }) => {
      const active = enabled.includes(value);
      return <button key={value} className="pr-filter" type="button" aria-pressed={active}
        disabled={disabled} onClick={() => onToggle(value)}>
        <span className="pr-filter-mark" aria-hidden="true">{active ? "✓" : "+"}</span>{label}
      </button>;
    })}
  </div>;
}

type PersonalPR = {
  id: string;
  url?: string;
  summary: string;
  author?: string;
  updated_at?: string;
  lifecycle?: string;
  outgoing?: boolean;
  assigned?: boolean;
  issues?: string[];
  reviewers?: { name: string; action?: string }[];
  common_status: string;
  label: string;
};
type PersonalPRList = {
  items: PersonalPR[];
  status: "loading" | "current" | "stale" | "error" | "disabled";
  last_success_at?: string;
};
export type PersonalBoard = { outgoing: PersonalPRList; assigned: PersonalPRList; linked?: PersonalPR[]; hidden_merged_ids?: string[] };
export const loadingPersonalBoard: PersonalBoard = {
  outgoing: { status: "loading", items: [] },
  assigned: { status: "loading", items: [] },
};

function compareUpdated(a?: string, b?: string) {
  if (!a || !b) return Number(!!a) - Number(!!b);
  const milliseconds = Date.parse(a) - Date.parse(b);
  if (milliseconds) return milliseconds;
  // Arcanum timestamps can carry more precision than Date preserves.
  const fraction = (value: string) => Number("0." + (value.match(/\.(\d+)/)?.[1] || "0"));
  return fraction(a) - fraction(b);
}

export function cardMatchesQuery(card: TaskCard, needle: string) {
  return [card.title, card.description, card.source_url, effectivePRID(card), card.ticket_url]
    .join(" ").toLowerCase().includes(needle);
}

export function personalBoardLayout(
  board: PersonalBoard,
  filters: readonly PRBoardFilter[],
  cards: TaskCard[],
  needle: string,
  editingLanes?: ReadonlyMap<string, string | undefined>,
) {
  const unique = new Map<string, { pr: PersonalPR; observedAt?: string }>();
  const visiblePRs = new Set<string>();
  for (const key of ["outgoing", "assigned"] as const) {
    const feed = board[key];
    for (const pr of feed.items) {
      if (filters.includes(key)) visiblePRs.add(pr.id);
      const previous = unique.get(pr.id);
      const updated = previous ? compareUpdated(pr.updated_at, previous.pr.updated_at) : 1;
      if (updated > 0 || updated === 0 && compareUpdated(feed.last_success_at, previous?.observedAt) > 0) {
        unique.set(pr.id, { pr, observedAt: feed.last_success_at });
      }
    }
  }
  const showLoose = filters.includes("unlinked");
  const showAll = allPRBoardFilters.every(filter => filters.includes(filter));
  const linkedVisible = (pr: PersonalPR) =>
    pr.outgoing && filters.includes("outgoing") || pr.assigned && filters.includes("assigned") ||
    !pr.outgoing && !pr.assigned && showAll;
  for (const pr of board.linked || []) {
    unique.set(pr.id, { pr });
    visiblePRs.delete(pr.id);
    if (linkedVisible(pr)) visiblePRs.add(pr.id);
  }

  // A card response can arrive before the corresponding board response.
  for (const card of cards) {
    const id = effectivePRID(card);
    if (!id || unique.has(id)) continue;
    unique.set(id, { pr: { id, summary: "", common_status: "", label: "Status pending" } });
    if (showAll) visiblePRs.add(id);
  }

  type Lane = { pr: PersonalPR; cards: TaskCard[]; matches: boolean };
  const lanes = new Map<string, Lane>();
  for (const { pr } of unique.values()) {
    if (!visiblePRs.has(pr.id)) continue;
    lanes.set(pr.id, { pr, cards: [], matches:
      [pr.id, pr.url, pr.summary, pr.author, ...(pr.issues || [])].join(" ").toLowerCase().includes(needle) });
  }
  const loose: TaskCard[] = [];
  const laneByCard = new Map<string, string>();
  for (const card of cards) {
    const id = effectivePRID(card);
    const matches = cardMatchesQuery(card, needle);
    const editingID = editingLanes?.get(card.id);
    if (editingLanes?.has(card.id) && !editingID && showLoose && matches) {
      loose.push(card);
      continue;
    }
    const lane = (editingID && lanes.get(editingID)) || (id && lanes.get(id));
    if (lane && (lane.matches || matches)) {
      lane.cards.push(card);
      laneByCard.set(card.id, lane.pr.id);
    } else if (!id && showLoose && matches) {
      loose.push(card);
    }
  }
  const linkedOnly = new Set((board.linked || []).map(pr => pr.id));
  const activeIDs = new Set(cards.map(effectivePRID));
  return {
    lanes: [...lanes.values()].filter(lane =>
      (lane.matches || lane.cards.length) && (!linkedOnly.has(lane.pr.id) || activeIDs.has(lane.pr.id) || lane.cards.length)
    ).sort((a, b) => compareUpdated(b.pr.updated_at, a.pr.updated_at) || a.pr.id.localeCompare(b.pr.id, "en", { numeric: true })),
    loose,
    laneByCard,
  };
}

export function PRLaneHeader({ pr, collapsedOnly = false, onToggleLane, onMoveDone, busy }: {
  pr: PersonalPR; collapsedOnly?: boolean; onToggleLane?: () => void; onMoveDone?: () => void; busy?: boolean;
}) {
  const url = arcanumReviewLink(pr.url || "")?.id === pr.id ? pr.url : `https://a.yandex-team.ru/review/${pr.id}`;
  const Header = collapsedOnly ? "div" : "summary";
  return <Header className="pr-lane-heading" onClick={onToggleLane && (event => {
    if (event.defaultPrevented || (event.target instanceof Element && event.target.closest("a,button"))) return;
    event.preventDefault();
    onToggleLane();
  })}>
    <span className={collapsedOnly ? "" : "pr-lane-chevron"} aria-hidden="true" />
    <a className="pr-lane-id" href={url} target="_blank" rel="noreferrer" aria-label={`Open Arcanum PR #${pr.id}`}>#{pr.id}</a>
    <strong className="pr-lane-title">{pr.summary}</strong>
    {pr.issues?.length ? <span className="pr-lane-issues">{pr.issues.join(", ")}</span> : null}
    {pr.author && <span className="pr-lane-author">{pr.author}</span>}
    {pr.reviewers?.length ? <span className="pr-lane-reviewers">
      {pr.reviewers.map(reviewer => reviewer.action === "ship" ? `${reviewer.name} ✓` : reviewer.name).join(", ")}
    </span> : null}
    <ArcStatusBadge status={{ lifecycle: pr.lifecycle, common_status: pr.common_status, label: pr.label }} />
    {pr.updated_at && <time className="pr-lane-updated" dateTime={pr.updated_at}>{new Date(pr.updated_at).toLocaleString(undefined, {
      month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
    })}</time>}
    {onMoveDone && <button className="pr-done-button" type="button" onClick={event => { event.preventDefault(); onMoveDone(); }} disabled={busy}>Move all to Done</button>}
  </Header>;
}

export function PersonalPRStatus({ board, filters }: { board: PersonalBoard; filters: readonly PRBoardFilter[] }) {
  const includeUnlinked = filters.includes("unlinked");
  const feeds = [
    ...(includeUnlinked || filters.includes("outgoing") ? [{ name: "Outgoing", feed: board.outgoing }] : []),
    ...(includeUnlinked || filters.includes("assigned") ? [{ name: "Assigned", feed: board.assigned }] : []),
  ];
  return <>{feeds.map(({ name, feed }) => {
    if (feed.status === "current" || feed.status === "stale") return null;
    const label = feed.status === "loading" ? "Loading PRs…"
      : feed.status === "disabled" ? "Arcanum login unavailable" : "PR list unavailable";
    return <p className="pr-list-notice" role="status" key={name}>
      {name} · {label}
    </p>;
  })}</>;
}
