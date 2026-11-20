import { arcanumReviewLink, type TaskCard } from "./model";
import { ArcStatusBadge } from "./PRStatusBadge";
import { trackerTicketKey } from "./ticket";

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
  updated_at: string;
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
export type PersonalBoard = { outgoing: PersonalPRList; assigned: PersonalPRList };
export const loadingPersonalBoard: PersonalBoard = {
  outgoing: { status: "loading", items: [] },
  assigned: { status: "loading", items: [] },
};

function compareUpdated(a: string, b: string) {
  const milliseconds = Date.parse(a) - Date.parse(b);
  if (milliseconds) return milliseconds;
  // Arcanum timestamps can carry more precision than Date preserves.
  const fraction = (value: string) => Number("0." + (value.match(/\.(\d+)/)?.[1] || "0"));
  return fraction(a) - fraction(b);
}

function directPR(card: TaskCard) {
  return card.arcanum_pr_id || arcanumReviewLink(card.source_url)?.id;
}

export function personalBoardLayout(
  board: PersonalBoard,
  filters: readonly PRBoardFilter[],
  cards: TaskCard[],
  relations: Iterable<TaskCard>,
  needle: string,
  editingLanes?: ReadonlyMap<string, string | undefined>,
) {
  const unique = new Map<string, { pr: PersonalPR; observedAt: string }>();
  const visiblePRs = new Set<string>();
  for (const key of ["outgoing", "assigned"] as const) {
    const feed = board[key];
    const visible = filters.includes(key);
    for (const pr of feed.items) {
      if (visible) visiblePRs.add(pr.id);
      const previous = unique.get(pr.id);
      const updated = previous ? compareUpdated(pr.updated_at, previous.pr.updated_at) : 1;
      const observedAt = feed.last_success_at || "";
      const observedLater = previous && observedAt
        && (!previous.observedAt || compareUpdated(observedAt, previous.observedAt) > 0);
      if (updated > 0 || (updated === 0 && observedLater)) {
        unique.set(pr.id, { pr, observedAt });
      }
    }
  }
  const ordered = [...unique.values()].map(value => value.pr).sort((a, b) =>
    compareUpdated(b.updated_at, a.updated_at) || a.id.localeCompare(b.id, "en", { numeric: true }),
  );
  const prsByTicket = new Map<string, string[]>();
  for (const pr of ordered) {
    for (const key of new Set(pr.issues?.map(issue => issue.toUpperCase()))) {
      const ids = prsByTicket.get(key) || [];
      ids.push(pr.id);
      prsByTicket.set(key, ids);
    }
  }
  const rank = new Map(ordered.map((pr, i) => [pr.id, i]));
  type Lane = { pr: PersonalPR; cards: TaskCard[]; references: TaskCard[]; matches: boolean };
  const lanes = new Map<string, Lane>(ordered.filter(pr => visiblePRs.has(pr.id)).map(pr => [pr.id, {
    pr, cards: [], references: [],
    matches: [pr.id, pr.url, pr.summary, pr.author, ...(pr.issues || [])].join(" ").toLowerCase().includes(needle),
  }]));

  const childrenPRs = new Map<string, Set<string>>();
  for (const child of relations) {
    const id = directPR(child);
    if (child.card_type !== "pr" || !child.parent_task_id || !id) continue;
    if (!childrenPRs.has(child.parent_task_id)) childrenPRs.set(child.parent_task_id, new Set());
    childrenPRs.get(child.parent_task_id)!.add(id);
  }
  const loose: TaskCard[] = [];
  const laneByCard = new Map<string, string>();
  const showLoose = filters.includes("unlinked");
  const showAll = allPRBoardFilters.every(filter => filters.includes(filter));
  for (const card of cards) {
    const related = childrenPRs.get(card.id) || new Set<string>();
    const explicit = directPR(card);
    const ticket = !explicit && !related.size && (card.card_type || "task") === "task"
      ? trackerTicketKey(card.ticket_url || "") : undefined;
    const ids = explicit ? [...new Set([explicit, ...related])]
      : ticket ? prsByTicket.get(ticket) || [] : [...related];
    const cardMatches = [card.title, card.description, card.source_url, explicit, card.ticket_url].join(" ").toLowerCase().includes(needle);
    // Moving a mounted inline form to another lane would discard its current input.
    const editingLaneID = editingLanes?.get(card.id);
    if (editingLanes?.has(card.id) && !editingLaneID && showLoose && cardMatches) {
      loose.push(card);
      continue;
    }
    const editingLane = editingLaneID && lanes.get(editingLaneID);
    const matchingLanes = ids
      .map(id => lanes.get(id))
      .filter((lane): lane is Lane => !!lane && (cardMatches || lane.matches));
    if (editingLane && (cardMatches || editingLane.matches) && !matchingLanes.includes(editingLane)) {
      matchingLanes.push(editingLane);
    }
    if (!matchingLanes.length) {
      if (cardMatches && (showAll || (showLoose && !ids.length))) loose.push(card);
      continue;
    }
    const primary = (editingLane && matchingLanes.includes(editingLane) ? editingLane : undefined)
      || matchingLanes.find(lane => lane.pr.id === explicit)
      || matchingLanes.reduce((first, next) => rank.get(next.pr.id)! < rank.get(first.pr.id)! ? next : first);
    primary.cards.push(card);
    laneByCard.set(card.id, primary.pr.id);
    for (const lane of matchingLanes) {
      if (lane !== primary) lane.references.push(card);
    }
  }
  return {
    lanes: [...lanes.values()].filter(lane => lane.matches || lane.cards.length || lane.references.length),
    loose,
    laneByCard,
  };
}

export function PRLaneHeader({ pr, collapsedOnly = false, onToggleLane }: {
  pr: PersonalPR; collapsedOnly?: boolean; onToggleLane?: () => void;
}) {
  const url = arcanumReviewLink(pr.url || "")?.id === pr.id ? pr.url : `https://a.yandex-team.ru/review/${pr.id}`;
  const Header = collapsedOnly ? "div" : "summary";
  return <Header className="pr-lane-heading" onClick={onToggleLane && (event => {
    if (event.defaultPrevented || (event.target instanceof Element && event.target.closest("a"))) return;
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
    <ArcStatusBadge status={{ common_status: pr.common_status, label: pr.label }} />
    <time className="pr-lane-updated" dateTime={pr.updated_at}>{new Date(pr.updated_at).toLocaleString(undefined, {
      month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
    })}</time>
  </Header>;
}

export function PersonalPRStatus({ board, filters }: { board: PersonalBoard; filters: readonly PRBoardFilter[] }) {
  const includeUnlinked = filters.includes("unlinked");
  const feeds = [
    ...(includeUnlinked || filters.includes("outgoing") ? [{ name: "Outgoing", feed: board.outgoing }] : []),
    ...(includeUnlinked || filters.includes("assigned") ? [{ name: "Assigned", feed: board.assigned }] : []),
  ];
  return <>{feeds.map(({ name, feed }) => {
    if (feed.status === "current") return null;
    const label = feed.status === "stale" ? "Showing saved PRs" : feed.status === "loading" ? "Loading PRs…"
      : feed.status === "disabled" ? "Arcanum login unavailable" : "PR list unavailable";
    return <p className="pr-list-notice" role="status" key={name}>
      {name} · {label}{feed.last_success_at && <> · {new Date(feed.last_success_at).toLocaleString()}</>}
    </p>;
  })}</>;
}
