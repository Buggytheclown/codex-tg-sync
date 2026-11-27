import ArrowUpRight from "@gravity-ui/icons/ArrowUpRight";
import CirclePauseFill from "@gravity-ui/icons/CirclePauseFill";
import { Button, Label, Link } from "@gravity-ui/uikit";
import { useId } from "react";
import type { ReactNode } from "react";

import { PollingDot } from "./CardPollers";
import { arcanumReviewLink, effectivePRID, type TaskCard } from "./model";
import { PRParticipant } from "./PRParticipant";
import { ArcStatusBadge } from "./PRStatusBadge";

const personalLists = ["outgoing", "assigned"] as const;
type PersonalListID = typeof personalLists[number];
export const boardSections = [...personalLists, "unlinked", "linked", "releases"] as const;
export type BoardSectionID = typeof boardSections[number];
type PRSectionID = Exclude<BoardSectionID, "unlinked">;
export const boardSectionLabels: Record<BoardSectionID, string> = {
  outgoing: "Outgoing", assigned: "Assigned", unlinked: "w/o PRs", linked: "Linked PRs", releases: "Releases",
};

export type InlineEditLocation = {
  lane?: string;
  section?: BoardSectionID;
  roles: { initial?: string; changed: boolean };
};

export type BoardRelease = { key: string; process: string; version?: string; status: string; url?: string };
type PersonalPR = {
  release?: BoardRelease;
  other_releases?: BoardRelease[];
  release_inactive?: boolean;
  release_error?: string;
  id: string;
  url?: string;
  summary: string;
  author?: string;
  updated_at?: string;
  lifecycle?: string;
  outgoing?: boolean;
  assigned?: boolean;
  issues?: string[] | null;
  reviewers?: { name: string; action?: string }[];
  common_status: string;
  label: string;
};
type PersonalPRList = {
  items: PersonalPR[];
  status: "loading" | "current" | "stale" | "error" | "disabled";
  last_success_at?: string;
};
export type PersonalBoard = {
  releases_enabled?: boolean;
  outgoing: PersonalPRList;
  assigned: PersonalPRList;
  linked?: PersonalPR[];
  hidden_merged_ids?: string[];
  ticket_match_notice?: string;
};
export const loadingPersonalBoard: PersonalBoard = {
  outgoing: { status: "loading", items: [] },
  assigned: { status: "loading", items: [] },
};

export function isClosedPR(lifecycle?: string) {
  return lifecycle === "merged" || lifecycle === "discarded";
}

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

function hasListSnapshot(list: PersonalPRList) {
  return list.status === "current" || list.status === "stale";
}

function acceptPersonalPRList(previous: PersonalPRList, next: PersonalPRList, discarded: ReadonlySet<string>): PersonalPRList {
  return next.status === "error" && !next.last_success_at && hasListSnapshot(previous)
    ? { ...previous, items: previous.items.filter(pr => !discarded.has(pr.id)), status: "stale" }
    : next;
}

export function acceptPersonalBoard(previous: PersonalBoard, next: PersonalBoard): PersonalBoard {
  const discarded = new Set([...(previous.linked || []), ...(next.linked || [])]
    .filter(pr => pr.lifecycle === "discarded").map(pr => pr.id));
  const outgoing = acceptPersonalPRList(previous.outgoing, next.outgoing, discarded);
  const assigned = acceptPersonalPRList(previous.assigned, next.assigned, discarded);
  // A successful local response can confirm Merged while one open list is
  // unavailable. Its cached rows must not revive that PR after Done.
  const merged = new Set([
    ...(previous.hidden_merged_ids || []),
    ...(previous.linked || []).filter(pr => pr.lifecycle === "merged").map(pr => pr.id),
  ]);
  const hidden = new Set(next.hidden_merged_ids);
  for (const list of [outgoing, assigned]) {
    if (list.status !== "stale") continue;
    for (const pr of list.items) if (merged.has(pr.id)) hidden.add(pr.id);
  }
  return { ...next, outgoing, assigned, hidden_merged_ids: [...hidden] };
}
export function personalListNotice(board: PersonalBoard, section: BoardSectionID) {
  if (section === "releases" && !board.linked?.some(pr => pr.release)) return "No linked releases yet";
  if (section !== "outgoing" && section !== "assigned") return;
  const list = board[section];
  if (hasListSnapshot(list)) return;
  if (list.status === "loading") return "Loading PRs…";
  if (list.status === "disabled") return "Arcanum login unavailable";
  return "PR list unavailable";
}

function pausedWatchFor(card: TaskCard, prID: string) {
  if ((card.column !== "inbox" && card.column !== "todo") || !card.polling) return false;
  const { rules, type } = card.polling;
  return rules?.length
    ? rules.some(rule => rule.type === "pr_wait" && (!rule.pr_id || rule.pr_id === prID))
    : type === "pr_wait";
}

export function personalBoardLayout(
  board: PersonalBoard,
  collapsed: ReadonlySet<BoardSectionID>,
  cards: TaskCard[],
  needle: string,
  inlineEdits: ReadonlyMap<string, InlineEditLocation>,
) {
  type Entry = { pr: PersonalPR; observedAt?: string; roles: Set<PersonalListID> };
  const unique = new Map<string, Entry>();
  const hidden = new Set(board.hidden_merged_ids);
  for (const role of personalLists) {
    const feed = board[role];
    for (const pr of feed.items) {
      if (hidden.has(pr.id)) continue;
      const previous = unique.get(pr.id);
      const roles = previous?.roles || new Set<PersonalListID>();
      roles.add(role);
      const updated = previous ? compareUpdated(pr.updated_at, previous.pr.updated_at) : 1;
      if (updated > 0 || updated === 0 && compareUpdated(feed.last_success_at, previous?.observedAt) > 0) {
        unique.set(pr.id, { pr, roles, observedAt: feed.last_success_at });
      }
    }
  }
  for (const pr of board.linked || []) {
    const roles = new Set(personalLists.filter(role => pr[role]));
    unique.set(pr.id, { pr, roles });
  }

  // A card response can arrive before the corresponding board response.
  for (const card of cards) {
    const id = effectivePRID(card);
    if (!id || unique.has(id)) continue;
    unique.set(id, { pr: { id, summary: "", common_status: "", label: "Status pending" }, roles: new Set() });
  }

  type Lane = Entry & { pausedWatches: Map<string, string>; cards: TaskCard[]; matches: boolean; editingSection?: PRSectionID };
  const byID = new Map<string, Lane>();
  for (const [id, entry] of unique) {
    const pr = entry.pr;
    byID.set(id, { ...entry, pausedWatches: new Map(), cards: [], matches:
      [pr.id, pr.url, pr.summary, pr.author, ...(pr.issues || [])].join(" ").toLowerCase().includes(needle) });
  }

  const loose: TaskCard[] = [];
  const laneByCard = new Map<string, string>();
  const polledPRs = new Set<string>();
  const polledReleases = new Set<string>();
  for (const card of cards) {
    const id = effectivePRID(card);
    const linkedLane = id ? byID.get(id) : undefined;
    if (linkedLane?.roles.size && !isClosedPR(linkedLane.pr.lifecycle)
      && pausedWatchFor(card, linkedLane.pr.id)) {
      linkedLane.pausedWatches.set(card.id, card.title);
    }
    const polling = card.polling;
    if (card.column === "polling" && polling && !polling.problem) {
      const rules = polling.rules?.length ? polling.rules : [{ type: polling.type, pr_id: id }];
      for (const rule of rules) {
        if (rule.suppressed) continue;
        const target = (rule.pr_id || id)?.replace(/^\+?0*/, "");
        if (rule.type === "pr_wait" && target) polledPRs.add(target);
        if (rule.type === "release_prod" && linkedLane?.pr.release && !linkedLane.pr.release_inactive) {
          polledReleases.add(linkedLane.pr.release.key);
        }
      }
    }
    const matches = cardMatchesQuery(card, needle);
    const edit = inlineEdits.get(card.id);
    if (edit && !edit.lane && matches) {
      loose.push(card);
      continue;
    }
    const lane = (edit?.lane && byID.get(edit.lane)) || linkedLane;
    if (lane && (lane.matches || matches)) {
      lane.cards.push(card);
      laneByCard.set(card.id, lane.pr.id);
      const section = edit?.section;
      const rolesChanged = edit && (edit.roles.changed || edit.roles.initial !== [...lane.roles].join(","));
      if (section && section !== "unlinked" && (!collapsed.has(section) || rolesChanged)) {
        lane.editingSection = section;
      }
    } else if (!id && matches) {
      loose.push(card);
    }
  }

  const linkedOnly = new Set((board.linked || []).map(pr => pr.id));
  const activeIDs = new Set(cards.filter(card => card.column !== "done").map(effectivePRID));
  const lanes = [...byID.values()].filter(lane =>
    (lane.matches || lane.cards.length) && (!linkedOnly.has(lane.pr.id) || activeIDs.has(lane.pr.id) || lane.cards.length || lane.pr.release && !lane.pr.release_inactive)
  ).sort((a, b) => compareUpdated(b.pr.updated_at, a.pr.updated_at) || a.pr.id.localeCompare(b.pr.id, "en", { numeric: true }));

  function sectionFor(lane: Lane, opening?: PRSectionID): PRSectionID {
    if (lane.editingSection) return lane.editingSection;
    if (lane.pr.release && (!lane.pr.release_inactive || !activeIDs.has(lane.pr.id))) return "releases";
    if (lane.pr.release_inactive) return "linked";
    if (!lane.roles.has("outgoing")) return lane.roles.has("assigned") ? "assigned" : "linked";
    return lane.roles.has("assigned") && collapsed.has("outgoing") && opening !== "outgoing"
      && (!collapsed.has("assigned") || opening === "assigned") ? "assigned" : "outgoing";
  }

  const groups: Record<PRSectionID, Lane[]> = { outgoing: [], assigned: [], linked: [], releases: [] };
  const sectionsByPR = new Map<string, PRSectionID>();
  for (const lane of lanes) {
    const section = sectionFor(lane);
    groups[section].push(lane);
    sectionsByPR.set(lane.pr.id, section);
  }
  const outgoing = lanes.filter(lane => sectionFor(lane, "outgoing") === "outgoing");
  const assigned = lanes.filter(lane => sectionFor(lane, "assigned") === "assigned");
  const pausedSections = {
    outgoing: outgoing.some(lane => lane.pausedWatches.size > 0),
    assigned: assigned.some(lane => lane.pausedWatches.size > 0),
  };
  const counts = {
    outgoing: outgoing.length,
    assigned: assigned.length,
    linked: groups.linked.length,
    releases: groups.releases.length,
    unlinked: loose.filter(card => card.column !== "done").length,
  };
  return { lanes, groups, counts, pausedSections, sectionsByPR, loose, laneByCard, polledPRs, polledReleases };
}

export function PausedWatchMarker({ hint }: { hint: string }) {
  return <span className="paused-watch-marker" role="img" aria-label={hint} title={hint}>
    <CirclePauseFill width={14} height={14} aria-hidden="true" />
  </span>;
}

export function PRLaneHeader({ pr, roles, section, pausedWatches, polled, disclosure, actions, onMoveDone, busy }: {
  pr: PersonalPR; roles: ReadonlySet<PersonalListID>; section: PRSectionID;
  pausedWatches?: ReadonlyMap<string, string>;
  disclosure?: { expanded: boolean; controls: string; toggle: () => void };
  polled?: boolean; actions?: ReactNode; onMoveDone?: () => void; busy?: boolean;
}) {
  const url = pr.url && arcanumReviewLink(pr.url)?.id === pr.id ? pr.url : `https://a.yandex-team.ru/review/${pr.id}`;
  const extraRoles = personalLists.filter(role => role !== section && roles.has(role));
  const title = pr.summary || `PR #${pr.id}`;
  const author = section === "outgoing" ? undefined : pr.author;
  const reviewers = section === "assigned" ? undefined : pr.reviewers;
  const watchHint = pausedWatches?.size
    ? `PR watch paused. Return to Polling after reviewing the chat: ${[...pausedWatches.values()].join(", ")}` : undefined;
  return <div className="pr-lane-heading" onClick={disclosure && (event => {
    if (event.target instanceof Element && !event.target.closest("a, button, [role='menu']")) disclosure.toggle();
  })}>
    <div className="pr-lane-leading">
      {watchHint && <PausedWatchMarker hint={watchHint} />}
      {disclosure && <button type="button" className="pr-lane-toggle" onClick={disclosure.toggle}
        aria-label={title} aria-description={watchHint} aria-expanded={disclosure.expanded} aria-controls={disclosure.controls}>
        <span className="pr-lane-chevron" aria-hidden="true" />
      </button>}
      <Link className="pr-lane-id" href={url} target="_blank" rel="noreferrer" aria-label={`Open Arcanum PR #${pr.id}`}>#{pr.id}</Link>
      {actions}
    </div>
    <div className="pr-lane-title">
      <strong>{title}</strong>
      {!!pr.other_releases?.length && <div className="pr-release-links">{pr.other_releases.map(release => {
        const text = `${releaseTitle(release)} · ${releaseStatus(release)}`;
        return release.url ? <Link key={release.key} href={release.url} target="_blank" rel="noreferrer">{text}</Link>
          : <span key={release.key}>{text}</span>;
      })}</div>}
      {pr.release_error && <span className="pr-release-links" role="status">{pr.release_error}</span>}
      {extraRoles.length > 0 && <span className="pr-lane-roles">{extraRoles.map(role =>
        <Label key={role} size="2xs" theme={role === "outgoing" ? "info" : "utility"} className={`pr-lane-role ${role}`}>{boardSectionLabels[role]}</Label>
      )}</span>}
    </div>
    {(author || !!reviewers?.length) && <div className="pr-lane-people">
      {author && <PRParticipant name={author} />}
      {reviewers?.map(reviewer => <PRParticipant key={reviewer.name} name={reviewer.name} action={reviewer.action} reviewer />)}
    </div>}
    <div className="pr-lane-status">
      {onMoveDone && <Button view="flat" size="xs" className="pr-done-button" type="button" onClick={onMoveDone}
        title="Move all to Done" aria-label="Move all to Done" disabled={busy}>→ Done</Button>}
      {polled && <PollingDot label="PR watch active" />}
      <ArcStatusBadge status={{ lifecycle: pr.lifecycle, common_status: pr.common_status, label: pr.label }} />
    </div>
  </div>;
}

function releaseTitle(release: BoardRelease) {
  return release.version ? `${release.process} #${release.version}` : release.process;
}

function releaseStatus(release: BoardRelease) {
  if (release.status === "assembling") return "Assembling release";
  const status = release.status.replaceAll("_", " ");
  return status.charAt(0).toUpperCase() + status.slice(1);
}

export function ReleaseGroupHeader({ release, polled }: { release: BoardRelease; polled?: boolean }) {
  const title = releaseTitle(release);
  const statusID = useId();
  return <header className="release-group-heading">
    <h3 aria-describedby={statusID}>{release.url
      ? <Link href={release.url} target="_blank" rel="noreferrer">
          <span>{title}</span><ArrowUpRight width={14} height={14} aria-hidden="true" />
        </Link>
      : title}</h3>
    <span className="release-monitor">
      {polled && <PollingDot label="Release watch active" />}
      <span id={statusID}><Label size="2xs" theme={release.status === "in production" ? "success" : "utility"}>{releaseStatus(release)}</Label></span>
    </span>
  </header>;
}
