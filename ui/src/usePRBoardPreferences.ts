import { useEffect, useRef, useState } from "react";
import { boardSections, isClosedPR, type BoardSectionID, type PersonalBoard } from "./PersonalPRBoard";

const filtersKey = "codex-tg.pr-filters";
const sectionsKey = "codex-tg.pr-sections.v1";
const collapsedPrefix = "codex-tg.pr-collapsed.";
const unlinkedCollapsedKey = "codex-tg.unlinked-lane-collapsed";

export type BoardViewStorage = Pick<Storage, "getItem" | "setItem" | "removeItem" | "key" | "length">;
export const browserViewStorage = (): BoardViewStorage => window.localStorage;

function readSections(getStorage: () => BoardViewStorage): ReadonlySet<BoardSectionID> {
  const primary = boardSections.filter(section => section !== "linked" && section !== "releases");
  try {
    const storage = getStorage();
    const raw = storage.getItem(sectionsKey);
    if (raw !== null) {
      const saved: unknown = JSON.parse(raw);
      return new Set(Array.isArray(saved) && saved.every(value => boardSections.includes(value)) ? saved : []);
    }
    const collapsed = new Set<BoardSectionID>();
    try {
      const legacy: unknown = JSON.parse(storage.getItem(filtersKey) || "null");
      if (Array.isArray(legacy) && legacy.every(value => primary.some(section => section === value))) {
        for (const section of primary) if (!legacy.includes(section)) collapsed.add(section);
      }
    } catch {
      // The old w/o PRs preference is independent of the chip list.
    }
    if (storage.getItem(unlinkedCollapsedKey) === "true") collapsed.add("unlinked");
    return collapsed;
  } catch {
    // Use the defaults when storage or its contents are unavailable.
    return new Set();
  }
}

function readCollapsedPRs(getStorage: () => BoardViewStorage) {
  const collapsed = new Set<string>();
  try {
    const storage = getStorage();
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (!key?.startsWith(collapsedPrefix)) continue;
      const id = key.slice(collapsedPrefix.length);
      if (/^[1-9]\d*$/.test(id) && storage.getItem(key) === "true") collapsed.add(id);
    }
  } catch {
    // The board still supports collapsing lanes in memory.
  }
  return collapsed;
}

export function personalPRSnapshotPath(getStorage = browserViewStorage, showDone = false) {
  const ids = [...readCollapsedPRs(getStorage)].slice(0, 128);
  const params = [];
  if (ids.length) params.push(`collapsed=${ids.join(",")}`);
  if (showDone) params.push("done=true");
  return params.length ? `/v1/personal-prs?${params.join("&")}` : "/v1/personal-prs";
}

export function usePRBoardPreferences(board: PersonalBoard, getStorage: () => BoardViewStorage) {
  const [collapsedSections, setCollapsedSections] = useState(() => readSections(getStorage));
  const [collapsed, setCollapsed] = useState(() => readCollapsedPRs(getStorage));
  const terminal = useRef(new Set<string>());

  useEffect(() => {
    try {
      const storage = getStorage();
      if (storage.getItem(sectionsKey) === null) {
        storage.setItem(sectionsKey, JSON.stringify([...collapsedSections]));
      }
    } catch {
      // Nothing to migrate when storage is unavailable.
    }
  }, [collapsedSections, getStorage]);

  function toggleSection(section: BoardSectionID) {
    const next = new Set(collapsedSections);
    if (next.has(section)) next.delete(section);
    else next.add(section);
    setCollapsedSections(next);
    try {
      getStorage().setItem(sectionsKey, JSON.stringify([...next]));
    } catch {
      // Keep the current tab usable with storage disabled or full.
    }
  }

  function toggleLane(id: string) {
    const next = new Set(collapsed);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setCollapsed(next);
    try {
      const key = collapsedPrefix + id;
      if (next.has(id)) getStorage().setItem(key, "true");
      else getStorage().removeItem(key);
    } catch {
      // The in-memory state still reflects the interaction.
    }
  }

  useEffect(() => {
    const { outgoing, assigned } = board;
    if (!Array.isArray(outgoing.items) || !Array.isArray(assigned.items)) return;
    const linked = board.linked || [];
    const rows = [...outgoing.items, ...assigned.items, ...linked];
    const retained = new Set(rows.map(pr => pr.id));
    for (const pr of rows) {
      if (isClosedPR(pr.lifecycle)) terminal.current.add(pr.id);
      else if (pr.lifecycle === "open") terminal.current.delete(pr.id);
    }
    for (const id of board.hidden_merged_ids || []) terminal.current.add(id);
    const complete = outgoing.status === "current" && assigned.status === "current";
    const keep = (id: string) => retained.has(id) || !complete && !terminal.current.has(id);

    // Read the current keys so removals include preferences saved in other tabs.
    for (const id of readCollapsedPRs(getStorage)) {
      if (keep(id)) continue;
      try {
        getStorage().removeItem(collapsedPrefix + id);
      } catch {
        // The in-memory state is still pruned below.
      }
    }
    setCollapsed(current => {
      const kept = [...current].filter(keep);
      return kept.length === current.size ? current : new Set(kept);
    });
  }, [board, getStorage]);

  return { collapsedSections, collapsed, toggleSection, toggleLane };
}
