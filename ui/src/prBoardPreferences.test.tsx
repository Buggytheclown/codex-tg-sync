// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { App } from "./App";
import { compactTask, emptyConfig } from "./model";
import type { PersonalBoard } from "./PersonalPRBoard";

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

const chip = (name: string) => screen.getByRole("button", { name });
async function lane(id: string) {
  const header = await screen.findByRole("link", { name: `Open Arcanum PR #${id}` });
  const details = header.closest("details");
  if (!details) throw new Error(`Missing expandable lane for PR #${id}`);
  return details;
}
const toggle = (details: HTMLDetailsElement) => fireEvent.click(details.querySelector("summary")!);

beforeEach(() => {
  window.history.replaceState(null, "", "/");
  window.localStorage.clear();
  vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); window.localStorage.clear(); });

it("restores filter combinations and collapsed lanes, including an empty filter selection", async () => {
  mockBoard();
  const first = render(<App />);
  const lowerLane = await lane("42");
  const upperLane = await lane("43");
  expect(lowerLane.open).toBe(true);
  toggle(lowerLane);
  toggle(upperLane);
  toggle(upperLane);
  fireEvent.click(chip("Assigned"));
  fireEvent.click(chip("w/o PRs"));
  first.unmount();

  const second = render(<App />);
  expect((await lane("42")).open).toBe(false);
  expect((await lane("43")).open).toBe(true);
  expect(chip("Outgoing").getAttribute("aria-pressed")).toBe("true");
  expect(chip("Assigned").getAttribute("aria-pressed")).toBe("false");
  expect(chip("w/o PRs").getAttribute("aria-pressed")).toBe("false");
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "No matching PR" } });
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "" } });
  expect((await lane("42")).open).toBe(false);
  fireEvent.click(chip("Outgoing"));
  second.unmount();

  render(<App />);
  expect(screen.getByText("Select at least one category.")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  fireEvent.click(chip("Outgoing"));
  expect((await lane("42")).open).toBe(false);
  expect(window.localStorage.getItem(collapseKey("43"))).toBeNull();
});

it("keeps the w/o PRs lane's collapse state independent of PRs, filters and reloads", async () => {
  const update = mockBoard();
  const first = render(<App />);
  const prLane = await lane("42");
  const header = () => screen.getByText("w/o PRs", { selector: "summary strong" });
  const unlinked = () => header().closest("details")!;
  const count = (value: string) => within(unlinked()).getByText(value, { selector: "summary .count" });
  expect(unlinked().open).toBe(true);
  expect(count("1")).toBeTruthy();
  expect(within(unlinked()).getByText("Local task")).toBeTruthy();
  toggle(unlinked());
  expect(unlinked().open).toBe(false);
  expect(prLane.open).toBe(true);

  fireEvent.click(chip("w/o PRs"));
  expect(screen.queryByText("w/o PRs", { selector: "summary strong" })).toBeNull();
  fireEvent.click(chip("w/o PRs"));
  expect(unlinked().open).toBe(false);
  update({ outgoing: { status: "current", items: [] }, assigned: { status: "current", items: [] } });
  await waitFor(() => expect(screen.queryByText("Review #42")).toBeNull());
  expect(unlinked().open).toBe(false);
  first.unmount();

  render(<App />);
  await waitFor(() => expect(count("1")).toBeTruthy());
  expect(unlinked().open).toBe(false);
  const requests = vi.mocked(fetch).mock.calls.map(([url]) => String(url));
  expect(new Set(requests.filter(url => url.startsWith("/v1/personal-prs")))).toEqual(new Set(["/v1/personal-prs"]));
  toggle(unlinked());
  expect(unlinked().open).toBe(true);
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "No matching card" } });
  expect(count("0")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Add a task" })).toBeTruthy();
});

it("cleans up IDs only after both full lists are current, including hidden or cardless PRs", async () => {
  const update = mockBoard();
  render(<App />);
  toggle(await lane("42"));
  toggle(await lane("52"));
  // Simulate another tab writing a preference for a now cardless PR.
  window.localStorage.setItem(collapseKey("81"), "true");
  fireEvent.click(chip("Assigned"));
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #52" })).toBeNull();
  expect(window.localStorage.getItem(collapseKey("52"))).toBe("true");
  update({
    outgoing: { status: "current", items: [pr("43")] },
    assigned: { status: "stale", items: [pr("52")], last_success_at: "2026-01-01T12:00:00Z" },
  });
  await waitFor(() => expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull());
  fireEvent.click(chip("Assigned"));
  expect((await lane("52")).open).toBe(false);
  expect(screen.queryByText(/Showing saved PRs/)).toBeNull();
  fireEvent.click(chip("Assigned"));
  expect(window.localStorage.getItem(collapseKey("42"))).toBe("true");
  expect(window.localStorage.getItem(collapseKey("81"))).toBe("true");
  update({ outgoing: { status: "current", items: [pr("43")] }, assigned: { status: "current", items: [pr("52"), pr("81")] } });
  await waitFor(() => expect(window.localStorage.getItem(collapseKey("42"))).toBeNull());
  expect(window.localStorage.getItem(collapseKey("81"))).toBe("true");
  expect(window.localStorage.getItem(collapseKey("52"))).toBe("true");
  window.localStorage.removeItem(collapseKey("52"));
  fireEvent.click(chip("Assigned"));
  toggle(await lane("43"));
  expect(window.localStorage.getItem(collapseKey("52"))).toBeNull();
  update({ outgoing: { status: "current", items: [pr("42"), pr("43")] }, assigned: { status: "current", items: [] } });
  expect((await lane("42")).open).toBe(true);
  await waitFor(() => expect(window.localStorage.getItem(collapseKey("81"))).toBeNull());
});

it("uses defaults for malformed storage and remains interactive when storage throws", async () => {
  mockBoard();
  window.localStorage.setItem(filtersKey, '["outgoing", "broken"]');
  window.localStorage.setItem(collapseKey("42"), "broken");
  const first = render(<App />);
  expect((await lane("42")).open).toBe(true);
  expect(chip("Assigned").getAttribute("aria-pressed")).toBe("true");
  first.unmount();
  vi.spyOn(window, "localStorage", "get").mockImplementation(() => { throw new Error("Storage disabled"); });
  render(<App />);
  const details = await lane("42");
  toggle(details);
  expect(details.open).toBe(false);
  fireEvent.click(chip("Assigned"));
  expect(chip("Assigned").getAttribute("aria-pressed")).toBe("false");
});
