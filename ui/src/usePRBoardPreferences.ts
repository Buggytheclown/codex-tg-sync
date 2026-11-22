import { useEffect, useRef, useState } from "react";
import { boardSections, type BoardSectionID, type PersonalBoard } from "./PersonalPRBoard";

const filtersKey = "codex-tg.pr-filters";
const sectionsKey = "codex-tg.pr-sections.v1";
const collapsedPrefix = "codex-tg.pr-collapsed.";
const unlinkedCollapsedKey = "codex-tg.unlinked-lane-collapsed";

function readSections(): ReadonlySet<BoardSectionID> {
  const primary = boardSections.filter(section => section !== "linked");
  try {
    const storage = window.localStorage;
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

function readCollapsedPRs() {
  const collapsed = new Set<string>();
  try {
    const storage = window.localStorage;
    for (const key of Object.keys(storage)) {
      if (!key.startsWith(collapsedPrefix)) continue;
      const id = key.slice(collapsedPrefix.length);
      if (/^[1-9]\d*$/.test(id) && storage.getItem(key) === "true") collapsed.add(id);
    }
  } catch {
    // The board still supports collapsing lanes in memory.
  }
  return collapsed;
}

export function personalPRSnapshotPath() {
  const ids = [...readCollapsedPRs()].slice(0, 128);
  return ids.length ? `/v1/personal-prs?collapsed=${ids.join(",")}` : "/v1/personal-prs";
}

export function usePRBoardPreferences(board: PersonalBoard) {
  const [collapsedSections, setCollapsedSections] = useState(readSections);
  const [collapsed, setCollapsed] = useState(readCollapsedPRs);
  const terminal = useRef(new Set<string>());

  useEffect(() => {
    try {
      const storage = window.localStorage;
      if (storage.getItem(sectionsKey) === null) {
        storage.setItem(sectionsKey, JSON.stringify([...collapsedSections]));
      }
    } catch {
      // Nothing to migrate when storage is unavailable.
    }
  }, [collapsedSections]);

  function toggleSection(section: BoardSectionID) {
    const next = new Set(collapsedSections);
    if (next.has(section)) next.delete(section);
    else next.add(section);
    setCollapsedSections(next);
    try {
      window.localStorage.setItem(sectionsKey, JSON.stringify([...next]));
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
      if (next.has(id)) window.localStorage.setItem(key, "true");
      else window.localStorage.removeItem(key);
    } catch {
      // The in-memory state still reflects the interaction.
    }
  }

  useEffect(() => {
    const { outgoing, assigned } = board;
    if (!Array.isArray(outgoing.items) || !Array.isArray(assigned.items)) return;
    const linked = board.linked || [];
    const retained = new Set([...outgoing.items, ...assigned.items, ...linked].map(pr => pr.id));
    for (const pr of linked) if (pr.lifecycle === "merged") terminal.current.add(pr.id);
    for (const id of board.hidden_merged_ids || []) terminal.current.add(id);
    const complete = outgoing.status === "current" && assigned.status === "current";
    const keep = (id: string) => retained.has(id) || !complete && !terminal.current.has(id);

    // Read the current keys so removals include preferences saved in other tabs.
    for (const id of readCollapsedPRs()) {
      if (keep(id)) continue;
      try {
        window.localStorage.removeItem(collapsedPrefix + id);
      } catch {
        // The in-memory state is still pruned below.
      }
    }
    setCollapsed(current => {
      const kept = [...current].filter(keep);
      return kept.length === current.size ? current : new Set(kept);
    });
  }, [board]);

  return { collapsedSections, collapsed, toggleSection, toggleLane };
}
