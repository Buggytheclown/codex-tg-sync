// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { render } from "./testRender";
import { App } from "./App";
import { compactTask, emptyConfig } from "./model";
import { acceptPersonalBoard, personalBoardLayout, type PersonalBoard } from "./PersonalPRBoard";

const filtersKey = "codex-tg.pr-filters";
const collapseKey = (id: string) => `codex-tg.pr-collapsed.${id}`;
const pr = (id: string) => ({
  id, summary: `Review #${id}`, updated_at: "2026-01-01T12:00:00Z",
  common_status: "waiting_for_review", label: "Waiting for review",
});

function mockBoard() {
  let board: PersonalBoard = {
    outgoing: { status: "current", items: [pr("42"), pr("43")] },
    assigned: { status: "current", items: [pr("52")] },
  };
  const cards = ["42", "43", "52", ""].map(id => compactTask({
    id: id ? `card-${id}` : "local-task", title: id ? `Work for #${id}` : "Local task",
    description: "", card_type: id ? "pr" : "task",
    arcanum_pr_id: id, column: "inbox", position: 0, thread_id: "", source_url: "",
    source_key: "", config: emptyConfig(), version: 1, created_at: "", updated_at: "", requests: [],
  }));
  vi.stubGlobal("fetch", vi.fn(async (path: string) => ({
    ok: true, status: path === "/v1/board-presence" ? 204 : 200,
    json: async () => path.split("?")[0] === "/v1/personal-prs" ? board : path === "/v1/task-cards" ? cards : [],
  })));
  return (next: PersonalBoard) => { board = next; fireEvent.focus(window); };
}

const disclosure = (name: string) => screen.getByRole("button", { name });
const section = (name: string) => screen.getByRole("region", { name });
const count = (name: string) => section(name).querySelector(".board-section-count")?.textContent;
async function lane(id: string) {
  const header = await screen.findByRole("link", { name: `Open Arcanum PR #${id}` });
  const row = header.closest<HTMLElement>(".pr-lane");
  if (!row) throw new Error(`Missing lane for PR #${id}`);
  return row;
}
const laneToggle = (row: HTMLElement) => within(row).getByRole("button", { name: /^(Review|PR) #/ });
const isExpanded = (row: HTMLElement) => laneToggle(row).getAttribute("aria-expanded") === "true";
const toggle = (row: HTMLElement) => fireEvent.click(laneToggle(row));

beforeEach(() => {
  window.history.replaceState(null, "", "/");
  window.localStorage.clear();
  vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); window.localStorage.clear(); });

it("restores collapsed sections and individual lanes, including all sections collapsed", async () => {
  mockBoard();
  const first = render(<App />);
  const lowerLane = await lane("42");
  const upperLane = await lane("43");
  expect(isExpanded(lowerLane)).toBe(true);
  const link = within(lowerLane).getByRole("link", { name: "Open Arcanum PR #42" });
  expect(link.closest("button,summary")).toBeNull();
  expect(within(lowerLane).queryByText("Outgoing")).toBeNull();
  fireEvent.click(link);
  expect(isExpanded(lowerLane)).toBe(true);
  toggle(lowerLane);
  toggle(upperLane);
  toggle(upperLane);
  fireEvent.click(disclosure("Assigned"));
  fireEvent.click(disclosure("w/o PRs"));
  first.unmount();

  const second = render(<App />);
  expect(isExpanded(await lane("42"))).toBe(false);
  expect(isExpanded(await lane("43"))).toBe(true);
  expect(disclosure("Outgoing").getAttribute("aria-expanded")).toBe("true");
  expect(disclosure("Assigned").getAttribute("aria-expanded")).toBe("false");
  expect(disclosure("w/o PRs").getAttribute("aria-expanded")).toBe("false");
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "No matching PR" } });
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "" } });
  expect(isExpanded(await lane("42"))).toBe(false);
  fireEvent.click(disclosure("Outgoing"));
  second.unmount();

  render(<App />);
  for (const name of ["Outgoing", "Assigned", "w/o PRs"]) {
    expect(disclosure(name).getAttribute("aria-expanded")).toBe("false");
  }
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  fireEvent.click(disclosure("Outgoing"));
  expect(isExpanded(await lane("42"))).toBe(false);
  expect(window.localStorage.getItem(collapseKey("43"))).toBeNull();
});

it("migrates old choices once and keeps an empty set of collapsed sections", async () => {
  mockBoard();
  window.localStorage.setItem(filtersKey, '["outgoing", "unlinked"]');
  window.localStorage.setItem("codex-tg.unlinked-lane-collapsed", "true");
  const first = render(<App />);
  await lane("42");
  expect(disclosure("Assigned").getAttribute("aria-expanded")).toBe("false");
  expect(disclosure("w/o PRs").getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(disclosure("Assigned"));
  fireEvent.click(disclosure("w/o PRs"));
  first.unmount();
  render(<App />);
  await lane("52");
  expect(disclosure("Assigned").getAttribute("aria-expanded")).toBe("true");
  expect(disclosure("w/o PRs").getAttribute("aria-expanded")).toBe("true");
});

it("updates collapsed section counts from snapshots and applies search without opening them", async () => {
  const update = mockBoard();
  render(<App />);
  await lane("42");
  expect(count("Outgoing")).toBe("2");
  expect(count("w/o PRs")).toBe("1");
  fireEvent.click(disclosure("Outgoing"));
  fireEvent.click(disclosure("w/o PRs"));
  expect(within(section("w/o PRs")).queryByRole("button", { name: /Local task/ })).toBeNull();
  update({
    outgoing: { status: "current", items: [pr("42"), pr("43"), pr("72")] },
    assigned: { status: "current", items: [pr("52")] },
  });
  await waitFor(() => expect(count("Outgoing")).toBe("3"));
  expect(disclosure("Outgoing").getAttribute("aria-expanded")).toBe("false");
  expect(within(section("Outgoing")).queryByRole("link")).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "Work for #42" } });
  expect(count("Outgoing")).toBe("1");
  expect(count("w/o PRs")).toBe("0");
  expect(disclosure("w/o PRs").getAttribute("aria-expanded")).toBe("false");
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "" } });
  fireEvent.click(disclosure("Outgoing"));
  expect(await screen.findByRole("link", { name: "Open Arcanum PR #72" })).toBeTruthy();
  const requests = vi.mocked(fetch).mock.calls.map(([url]) => String(url));
  expect(new Set(requests.filter(url => url.startsWith("/v1/personal-prs")))).toEqual(new Set(["/v1/personal-prs"]));
});

it("keeps the last count on partial failure and accepts a subsequent empty result", async () => {
  const update = mockBoard();
  render(<App />);
  await lane("42");
  fireEvent.click(disclosure("Outgoing"));
  update({
    outgoing: { status: "error", items: [] },
    assigned: { status: "current", items: [pr("52"), pr("53")] },
  });
  await waitFor(() => expect(count("Assigned")).toBe("2"));
  expect(count("Outgoing")).toBe("2");
  expect(within(section("Outgoing")).queryByText("PR list unavailable")).toBeNull();
  update({
    outgoing: { status: "current", items: [] },
    assigned: { status: "current", items: [pr("52"), pr("53")] },
  });
  await waitFor(() => expect(count("Outgoing")).toBe("0"));
});

it("never reopens a confirmed merge from the cached feed after Done", () => {
  const current: PersonalBoard = {
    outgoing: { status: "current", items: [pr("42"), pr("43")] }, assigned: { status: "current", items: [] },
  };
  const partial: PersonalBoard = { ...current, outgoing: { status: "error", items: [] } };
  const merged = acceptPersonalBoard(current, {
    ...partial, linked: [{ ...pr("42"), lifecycle: "merged", outgoing: true }],
  });
  const afterDone = acceptPersonalBoard(merged, partial);
  const again = acceptPersonalBoard(afterDone, partial);
  expect(personalBoardLayout(again, new Set(), [], "", new Map()).groups.outgoing.map(lane => lane.pr.id)).toEqual(["43"]);
});

it("forgets a discarded PR in fallback rows and accepts it after a fresh reopen", () => {
  const open: PersonalBoard = { outgoing: { status: "current", items: [pr("42")] }, assigned: { status: "current", items: [] } };
  const partial: PersonalBoard = { ...open, outgoing: { status: "error", items: [] } };
  const discarded = acceptPersonalBoard(open, { ...partial, linked: [{ ...pr("42"), lifecycle: "discarded" }] });
  const done = acceptPersonalBoard(discarded, partial);
  expect(done.outgoing.items).toEqual([]);
  expect(acceptPersonalBoard(done, open).outgoing.items).toEqual(open.outgoing.items);
});

it("preserves the modal chat draft across successive PR role updates", async () => {
  const update = mockBoard();
  const outgoing = { status: "current" as const, items: [pr("42"), pr("43")] };
  const shared = { status: "current" as const, items: [pr("42"), pr("52")] };
  render(<App />);
  update({ outgoing, assigned: shared });
  const row = await lane("42");
  await within(row).findByText("Assigned", { selector: ".pr-lane-roles *" });
  fireEvent.click(within(row).getByRole("button", { name: "Link Codex: no chat linked" }));
  const editor = screen.getByRole("textbox", { name: "Chat ID or link" });
  fireEvent.change(editor, { target: { value: "Unsubmitted chat reference" } });
  update({ outgoing, assigned: { status: "current", items: [pr("52")] } });
  await waitFor(() => expect(within(row).queryByText("Assigned", { selector: ".pr-lane-roles *" })).toBeNull());
  update({ outgoing, assigned: shared });
  await within(row).findByText("Assigned", { selector: ".pr-lane-roles *" });
  expect(count("Assigned")).toBe("1");
  expect(within(section("Assigned")).queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: "Chat ID or link" }).value).toBe("Unsubmitted chat reference");
});

it("cleans up IDs only after both full lists are current, including hidden or cardless PRs", async () => {
  const update = mockBoard();
  render(<App />);
  toggle(await lane("42"));
  toggle(await lane("52"));
  // Simulate another tab writing a preference for a now cardless PR.
  window.localStorage.setItem(collapseKey("81"), "true");
  fireEvent.click(disclosure("Assigned"));
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #52" })).toBeNull();
  expect(window.localStorage.getItem(collapseKey("52"))).toBe("true");
  update({
    outgoing: { status: "current", items: [pr("43")] },
    assigned: { status: "stale", items: [pr("52")], last_success_at: "2026-01-01T12:00:00Z" },
  });
  await waitFor(() => expect(within(section("Outgoing")).queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull());
  fireEvent.click(disclosure("Assigned"));
  expect(isExpanded(await lane("52"))).toBe(false);
  expect(screen.queryByText(/Showing saved PRs/)).toBeNull();
  fireEvent.click(disclosure("Assigned"));
  expect(window.localStorage.getItem(collapseKey("42"))).toBe("true");
  expect(window.localStorage.getItem(collapseKey("81"))).toBe("true");
  update({ outgoing: { status: "current", items: [pr("43")] }, assigned: { status: "current", items: [pr("52"), pr("81")] } });
  await waitFor(() => expect(window.localStorage.getItem(collapseKey("42"))).toBeNull());
  expect(window.localStorage.getItem(collapseKey("81"))).toBe("true");
  expect(window.localStorage.getItem(collapseKey("52"))).toBe("true");
  window.localStorage.removeItem(collapseKey("52"));
  fireEvent.click(disclosure("Assigned"));
  toggle(await lane("43"));
  expect(window.localStorage.getItem(collapseKey("52"))).toBeNull();
  update({ outgoing: { status: "current", items: [pr("42"), pr("43")] }, assigned: { status: "current", items: [] } });
  expect(isExpanded(await lane("42"))).toBe(true);
  await waitFor(() => expect(window.localStorage.getItem(collapseKey("81"))).toBeNull());
});

it("uses defaults for malformed storage and remains interactive when storage throws", async () => {
  mockBoard();
  window.localStorage.setItem(filtersKey, '["outgoing", "broken"]');
  window.localStorage.setItem(collapseKey("42"), "broken");
  const first = render(<App />);
  expect(isExpanded(await lane("42"))).toBe(true);
  expect(disclosure("Assigned").getAttribute("aria-expanded")).toBe("true");
  first.unmount();
  vi.spyOn(window, "localStorage", "get").mockImplementation(() => { throw new Error("Storage disabled"); });
  render(<App />);
  const details = await lane("42");
  toggle(details);
  expect(isExpanded(details)).toBe(false);
  fireEvent.click(disclosure("Assigned"));
  expect(disclosure("Assigned").getAttribute("aria-expanded")).toBe("false");
});
