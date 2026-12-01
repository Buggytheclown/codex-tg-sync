// @vitest-environment jsdom
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { BoardHistoryDialog } from "./BoardHistoryDialog";
import type { BoardHistoryItem } from "./model";
import { render } from "./testRender";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const event: BoardHistoryItem = {
  id: "latest", task_id: "task", kind: "edited", event_key: "", result_task_id: "",
  created_at: "2026-11-30T09:00:00Z", task_title: "Release checklist",
  payload: { changes: [
    { path: ["description"], before: "Old text\nSecond line.", after: "New text\nSecond line." },
    { path: ["continuation_prompt"], before: "Old prompt\nSecond line.", after: "New prompt\nSecond line." },
    { path: ["thread_id"], after: "" },
  ] },
};

it("keeps the page after a failed continuation and retries the same cursor", async () => {
  const queries: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    queries.push(new URL(url, window.location.href).searchParams.get("cursor") ?? "");
    if (queries.length === 1) return Response.json({ items: [event], next_cursor: "latest" });
    if (queries.length === 2) throw Error("Connection lost");
    return Response.json({ items: [{ ...event, id: "older", task_title: "Earlier task", payload: {} }] });
  }));
  render(<BoardHistoryDialog onClose={vi.fn()} onOpenTask={vi.fn()} />);
  await screen.findByRole("button", { name: "Release checklist" });
  expect(screen.getByText("Unknown")).toBeDefined();
  expect(screen.getByText("Empty")).toBeDefined();
  expect(screen.getAllByText("Description")[0].tagName).toBe("LI");
  expect(screen.getAllByText("Default continuation prompt")[0].tagName).toBe("LI");
  fireEvent.click(screen.getByRole("button", { name: "Show details" }));
  expect(screen.getByText("Old text Second line.").textContent).toBe("Old text\nSecond line.");
  expect(screen.getByText("New prompt Second line.").textContent).toBe("New prompt\nSecond line.");
  fireEvent.click(screen.getByRole("button", { name: "Load more" }));
  await screen.findByText("Connection lost");
  expect(screen.getByRole("button", { name: "Release checklist" })).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Retry history" }));
  await screen.findByRole("button", { name: "Earlier task" });
  expect(queries).toEqual(["", "latest", "latest"]);
});

it("retains filtered rows when the previous request completes late", async () => {
  let previous!: (response: Response) => void;
  vi.stubGlobal("fetch", vi.fn((url: string) => {
    if (new URL(url, window.location.href).searchParams.get("type") === "created") {
      return Promise.resolve(Response.json({ items: [{ ...event, id: "creation", kind: "created", task_title: "New task" }] }));
    }
    return new Promise<Response>(resolve => { previous = resolve; });
  }));
  render(<BoardHistoryDialog onClose={vi.fn()} onOpenTask={vi.fn()} />);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("combobox", { name: "Event type" }));
  fireEvent.click(await screen.findByRole("option", { name: "Creations" }));
  await screen.findByRole("button", { name: "New task" });
  await act(async () => { previous(Response.json({ items: [event] })); });
  expect(screen.queryByRole("button", { name: "Release checklist" })).toBeNull();
  expect(screen.getByRole("button", { name: "New task" })).toBeDefined();
});

it("shows title comparisons in the event alongside compact status changes", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({ items: [{
    ...event,
    payload: { changes: [
      { path: ["title"], before: "Verify reconciliation", after: "Verify reconciliation after a duplicate payment retry" },
      { path: ["column"], before: "todo", after: "done" },
    ] },
  }] })));
  render(<BoardHistoryDialog onClose={vi.fn()} onOpenTask={vi.fn()} />);
  const history = within(await screen.findByRole("list", { name: "Board events" }));
  expect(history.getByText("Before", { selector: "dt" })).toBeDefined();
  expect(history.getByText("After", { selector: "dt" })).toBeDefined();
  expect(history.getByText("Verify reconciliation after a duplicate payment retry")).toBeDefined();
  expect(history.queryByRole("button", { name: "Show details" })).toBeNull();
  expect(history.getByText("TODO").tagName).toBe("DEL");
  expect(history.getByText("Done").tagName).toBe("INS");
});
