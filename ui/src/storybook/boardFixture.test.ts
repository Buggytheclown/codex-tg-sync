import { describe, expect, it } from "vitest";
import { createBoardFixture, demoPR } from "./boardFixture";
import { isSource } from "../model";
import { personalBoardLayout } from "../PersonalPRBoard";

describe("Storybook board state", () => {
  it("reads newly created Task and PR cards through the list and detail routes' shared data", () => {
    const board = createBoardFixture("creation");
    const task = board.create({ title: "Write the design notes", ticket_url: "DEMO-78" })!;
    const pr = board.create({ title: "Review the author notes", card_type: "pr", source_url: "9151" })!;
    expect(board.details(task.id)).toMatchObject({ column: "todo", ticket_url: "https://st.yandex-team.ru/DEMO-78" });
    expect(board.details(pr.id)).toMatchObject({ column: "todo", card_type: "pr", arcanum_pr_id: "9151" });
    expect(board.cards(false).map(card => card.id)).toEqual(expect.arrayContaining([task.id, pr.id]));
    expect(board.cards(true).map(card => card.id)).not.toContain(task.id);
  });

  it("shows ten ordered loose cards and active PR watches in the long-list examples", () => {
    const board = createBoardFixture("long", { longList: true });
    const cards = board.cards(false).filter(card => !isSource(card));
    const { loose } = personalBoardLayout(board.personalPRs(), new Set(), cards, "", new Map());
    expect(loose).toHaveLength(10);
    expect(new Set(loose.map(card => card.position)).size).toBe(10);
    expect(loose.filter(card => card.column === "polling" && card.polling?.rules?.some(rule => rule.type === "pr_wait"))).toHaveLength(2);
  });

  it("includes a role-free linked lane in the dense fixture while its card is active", () => {
    const board = createBoardFixture("dense", { dense: true });
    const linked = board.personalPRs().linked!.find(pr => !pr.outgoing && !pr.assigned)!;
    const card = board.cards(false).find(task => task.linked_pr_id === linked.id)!;
    const layout = personalBoardLayout(board.personalPRs(), new Set(["assigned"]), board.cards(false), "", new Map());
    expect(layout.groups.linked.map(lane => lane.pr.id)).toContain(linked.id);
    expect(board.personalPRs().outgoing.items.length).toBeGreaterThan(3);
    expect(board.personalPRs().assigned.items.length).toBeGreaterThan(2);
    expect(board.move(card.id, card.version, "done")?.column).toBe("done");
    expect(board.personalPRs().linked?.some(pr => pr.id === linked.id)).toBe(false);
  });

  it("rejects a queued save from a previous visit even when both versions match", () => {
    const first = createBoardFixture("first");
    const next = createBoardFixture("next");
    const old = first.details(first.selectedID)!;
    expect(next.save(old.id, old.version, { title: "Late save" })).toBeUndefined();
    expect(next.details(next.selectedID)?.title).toBe(old.title);
    const updated = next.save(next.selectedID, old.version, { title: "Edited on this visit" });
    expect(updated?.version).toBe(old.version + 1);
    expect(next.details(next.selectedID)?.title).toBe("Edited on this visit");
    expect(next.save(next.selectedID, old.version, { title: "Stale version" })).toBeUndefined();
  });

  it("reads inline priority and ticket edits back from the same board and task", () => {
    const board = createBoardFixture("visit");
    const initial = board.cards(false).find(card => card.title === "Add a retry regression test")!;
    const prioritized = board.save(initial.id, initial.version, { priority: "high" })!;
    expect(board.save(initial.id, initial.version, { ticket_url: "" })).toBeUndefined();
    const linked = board.save(initial.id, prioritized.version, { ticket_url: "https://st.yandex-team.ru/DEMO-78" })!;
    const changes = { priority: "high", ticket_url: linked.ticket_url, version: initial.version + 2 };
    expect(board.cards(false).find(card => card.id === initial.id)).toMatchObject(changes);
    expect(board.details(initial.id)).toMatchObject(changes);
  });

  it("moves the exact preview set and reads it back from the archive", () => {
    const board = createBoardFixture("visit");
    const preview = board.preview(demoPR.merged);
    expect(preview.length).toBeGreaterThan(1);
    expect(board.completePR(demoPR.merged, preview.slice(0, 1))).toBeUndefined();
    expect(board.completePR(demoPR.merged, preview.map(card => ({
      ...card, version: card.version + 1,
    })))).toBeUndefined();
    expect(board.preview(demoPR.merged)).toEqual(preview);
    const moved = board.completePR(demoPR.merged, preview)!;
    expect(moved).toHaveLength(preview.length);
    for (const card of preview) {
      expect(board.cards(false).some(item => item.id === card.id)).toBe(false);
      expect(board.cards(true)).toContainEqual(expect.objectContaining({
        id: card.id, column: "done", version: card.version + 1, done_at: expect.any(String),
      }));
    }
    expect(board.personalPRs().linked?.map(pr => pr.id)).toEqual([demoPR.discarded]);
  });
});
