import { useEffect, useRef, useState } from "react";
import { allPRBoardFilters, type PersonalBoard, type PRBoardFilter } from "./PersonalPRBoard";

const filtersKey = "codex-tg.pr-filters";
const collapsedPrefix = "codex-tg.pr-collapsed.";
const unlinkedCollapsedKey = "codex-tg.unlinked-lane-collapsed";

function readFilters(): readonly PRBoardFilter[] {
  try {
    const raw = window.localStorage.getItem(filtersKey);
    const saved: unknown = raw === null ? null : JSON.parse(raw);
    if (Array.isArray(saved) && saved.every(value => allPRBoardFilters.includes(value))) {
      return allPRBoardFilters.filter(filter => saved.includes(filter));
    }
  } catch {
    // Use the defaults when storage or its contents are unavailable.
  }
  return allPRBoardFilters;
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
  const [filters, setFilters] = useState(readFilters);
  const [collapsed, setCollapsed] = useState(readCollapsedPRs);
  const [unlinkedCollapsed, setUnlinkedCollapsed] = useState(() => {
    try {
      return window.localStorage.getItem(unlinkedCollapsedKey) === "true";
    } catch {
      return false;
    }
  });
  const terminal = useRef(new Set<string>());

  function toggleFilter(filter: PRBoardFilter) {
    const next = filters.includes(filter) ? filters.filter(value => value !== filter) : [...filters, filter];
    setFilters(next);
    try {
      window.localStorage.setItem(filtersKey, JSON.stringify(next));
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

  function toggleUnlinkedLane() {
    const next = !unlinkedCollapsed;
    setUnlinkedCollapsed(next);
    try {
      if (next) window.localStorage.setItem(unlinkedCollapsedKey, "true");
      else window.localStorage.removeItem(unlinkedCollapsedKey);
    } catch {
      // Keep the state for the current tab when storage is unavailable.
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

  return { filters, collapsed, toggleFilter, toggleLane, unlinkedCollapsed, toggleUnlinkedLane };
}
