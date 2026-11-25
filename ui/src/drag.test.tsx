// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { render } from "./testRender";
import { App } from "./App";
import { compactTask, defaultPolling, emptyConfig } from "./model";
import type { Task } from "./model";
import { placeTask } from "./taskOrder";

const task = (id: string, extra: Partial<Task> = {}): Task => ({
  id, title: `Task ${id}`, description: "", column: "todo", position: 0,
  thread_id: "", source_url: "", source_key: "", source_task_id: "",
  config: emptyConfig(), version: 1, created_at: "", updated_at: "", requests: [], ...extra,
});
const reply = (payload: unknown, status = 200) => ({ ok: status < 400, status, json: async () => payload });
type Reply = ReturnType<typeof reply>;
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}
let rows: Task[], writes: { path: string; body: any }[], invalidate: () => void;
let heldRead: Promise<Reply> | null, heldMove: Promise<Reply> | null;
const transfer = () => ({ setData: vi.fn(), getData: () => "c", effectAllowed: "", dropEffect: "" });
function dragEvent(element: Element, type: string, y: number, dataTransfer: ReturnType<typeof transfer>) {
  fireEvent(element, Object.assign(new Event(type, { bubbles: true, cancelable: true }), { clientY: y, dataTransfer }));
}
function card(id: string) { return document.querySelector<HTMLElement>(`[data-task-id="${id}"]`)!; }
function order(column = "Active") {
  return Array.from(screen.getByRole("region", { name: column === "Done" ? "Done column" : "Active tasks" })
    .querySelectorAll<HTMLElement>("[data-task-id], .drop-placeholder"))
    .filter(element => !element.closest(".drag-origin"))
    .map((element) => element.dataset.taskId || "placeholder");
}
async function startDrag() {
  await screen.findByRole("button", { name: /Task c/ });
  ["a", "b", "c"].forEach((id, i) => {
    const rect = { top: 100 + i * 100, height: 80, bottom: 180 + i * 100,
      width: 200, left: 0, right: 200, x: 0, y: 100 + i * 100, toJSON() {} };
    vi.spyOn(card(id), "getBoundingClientRect").mockReturnValue(rect);
    vi.spyOn(card(id).closest(".card-with-link")!, "getBoundingClientRect").mockReturnValue(rect);
  });
  const dataTransfer = transfer();
  dragEvent(card("c"), "dragstart", 320, dataTransfer);
  return dataTransfer;
}
let hitTarget: Element | null = null;
beforeEach(() => {
  rows = [task("a"), task("b"), task("c")]; writes = [];
  hitTarget = null;
  Object.defineProperty(document, "elementFromPoint", { configurable: true, value: () => hitTarget });
  vi.stubGlobal("PointerEvent", class extends MouseEvent {
    pointerId: number; pointerType: string; isPrimary = true;
    constructor(type: string, init: PointerEventInit) { super(type, init); this.pointerId = init.pointerId || 1; this.pointerType = init.pointerType || "mouse"; }
  });
  heldRead = heldMove = null;
  window.localStorage.clear();
  window.history.replaceState(null, "", "/");
  vi.stubGlobal("EventSource", class {
    addEventListener(_name: string, listener: () => void) { invalidate = listener; }
    close() {} onopen = null; onerror = null;
  });
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    if(path==="/v1/task-cards?column=done")return reply(rows.filter(task=>task.column==="done").map(task=>compactTask(task)));
    if (path === "/v1/task-cards") return heldRead || reply(rows.filter(task=>task.column!=="done").map(task => compactTask(task)));
    if (!options?.method || options.method === "GET") return reply(rows.find((t) => path === `/v1/tasks/${t.id}`) || []);
    if (options?.method === "POST" && (path.endsWith("/move") || path.endsWith("/reorder"))) {
      const body = JSON.parse(options.body as string);
      writes.push({ path, body });
      if (heldMove) return heldMove;
      const current = rows.find((t) => t.id === path.split("/")[3])!;
      rows = placeTask(rows, current, body.column, body.before_task_id);
      rows = rows.map((t) => t.id === current.id ? { ...t, version: t.version + 1 } : t);
      const saved = rows.find((t) => t.id === current.id)!;
      return reply(path.endsWith("/reorder") ? compactTask(saved) : saved);
    }
    return reply([]);
  }));
});
afterEach(() => { cleanup(); delete (document as Partial<Document>).elementFromPoint; vi.unstubAllGlobals(); vi.restoreAllMocks(); });

it("uses the first Escape to cancel a drag and the next Escape to dismiss details", async () => {
  window.history.replaceState(null, "", "/?task=c");
  render(<App />);
  await screen.findByLabelText("Title");
  const dataTransfer = await startDrag();
  dragEvent(screen.getByRole("region", { name: "Active tasks" }), "dragover", 110, dataTransfer);
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  expect(screen.getByLabelText("Title")).toBeTruthy();
  fireEvent.keyDown(window, { key: "Escape" });
  await screen.findByRole("img", { name: "No task selected" });
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
  expect(writes).toHaveLength(0);
});

it("marks the insertion edge without adding row height and reorders equal positions", async () => {
  render(<App />);
  const dataTransfer = await startDrag();
  expect(card("c").classList.contains("grabbed")).toBe(true);
  expect(screen.queryByText("Moving")).toBeNull();
  expect(order()).toEqual(["a", "b"]);
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 160, dataTransfer);
  expect(order()).toEqual(["a", "placeholder", "b"]);
  expect(screen.getByLabelText("Drop task here").style.minHeight).toBe("");
  dragEvent(column, "dragover", 110, dataTransfer);
  expect(order()).toEqual(["placeholder", "a", "b"]);
  dragEvent(column, "drop", 110, dataTransfer);
  await waitFor(() => expect(order()).toEqual(["c", "a", "b"]));
  expect(vi.mocked(fetch).mock.calls.some(([path]) => /^\/v1\/tasks\/[^/]+$/.test(String(path)))).toBe(false);
  expect(writes).toEqual([{ path: "/v1/tasks/c/reorder", body: { expected_version: 1, column: "todo", before_task_id: "a" } }]);
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  expect(card("c").classList.contains("grabbed")).toBe(false);
  cleanup(); render(<App />);
  await screen.findByText("Task c");
  expect(order()).toEqual(["c", "a", "b"]);
});

it("keeps just the original slot on lift and skips a same-position drop", async () => {
  render(<App />);
  const dataTransfer = await startDrag();
  expect(order()).toEqual(["a", "b"]);
  expect(screen.queryByLabelText('Drop task here')).toBeNull();
  expect(card("c").closest('.drag-origin')).not.toBeNull();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 330, dataTransfer);
  dragEvent(column, "drop", 330, dataTransfer);
  expect(order()).toEqual(["a", "b", "c"]);
  expect(writes).toEqual([]);
});

it.each(["dragend", "Escape"])("clears grabbed card and placeholder on %s without a write", async (cancel) => {
  render(<App />);
  const dataTransfer = await startDrag();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 110, dataTransfer);
  if (cancel === "Escape") {
    fireEvent.keyDown(window, { key: "Escape" });
    dragEvent(column, "drop", 110, dataTransfer);
  } else dragEvent(card("c"), "dragend", 110, dataTransfer);
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  expect(card("c").classList.contains("grabbed")).toBe(false);
  expect(writes).toEqual([]);
});

it("keeps optimistic position through old snapshots and settles without awaiting a full-board read", async () => {
  render(<App />);
  await screen.findByText("Task c");
  const oldRead = deferred<Reply>(); heldRead = oldRead.promise;
  act(() => invalidate());
  const move = deferred<Reply>(); heldMove = move.promise;
  const dataTransfer = await startDrag();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 110, dataTransfer);
  dragEvent(column, "drop", 110, dataTransfer);
  expect(order()).toEqual(["c", "a", "b"]);
  expect(card("c").getAttribute("aria-busy")).toBe("true");
  expect(screen.getByText("Saving position…")).toBeTruthy();
  await act(async () => oldRead.resolve(reply(rows)));
  act(() => invalidate());
  expect(order()).toEqual(["c", "a", "b"]);
  const backgroundRead = deferred<Reply>(); heldRead = backgroundRead.promise;
  rows = placeTask(rows, rows[2], "todo", "a");
  const saved = { ...rows.find((t) => t.id === "c")!, version: 2 };
  await act(async () => move.resolve(reply(saved)));
  expect(card("c").getAttribute("aria-busy")).toBe("false");
  expect(screen.queryByText("Saving position…")).toBeNull();
  expect(order()).toEqual(["c", "a", "b"]);
  await act(async () => backgroundRead.resolve(reply(rows)));
  expect(order()).toEqual(["c", "a", "b"]);
});

it.each([500, 409])("rolls back a failed save (%s), reconciles, and retains the actionable error", async (status) => {
  render(<App />);
  const move = deferred<Reply>(); heldMove = move.promise;
  const dataTransfer = await startDrag();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 110, dataTransfer);
  dragEvent(column, "drop", 110, dataTransfer);
  expect(order()).toEqual(["c", "a", "b"]);
  await act(async () => move.resolve(reply({ error: "Move rejected" }, status)));
  expect(order()).toEqual(["a", "b", "c"]);
  expect(screen.getByRole("alert").textContent).toContain(status === 409 ? "retry your move" : "Position was not saved");
  expect(card("c").getAttribute("aria-busy")).toBe("false");
});

it("refreshes queued changes after cancellation and removes the temporary drop target", async () => {
  render(<App />);
  const dataTransfer = await startDrag();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 5, dataTransfer);
  expect(order()).toEqual(["placeholder", "a", "b"]);
  expect(within(column).queryByRole("img", { name: "Inbox is empty" })).toBeNull();
  rows = [...rows, task("d")];
  act(() => invalidate());
  expect(screen.queryByText("Task d")).toBeNull();
  dragEvent(card("c"), "dragend", 5, dataTransfer);
  await screen.findByText("Task d");
  expect(within(column).queryByRole("heading")).toBeNull();
  expect(order()).toEqual(["a", "b", "c", "d"]);
});

it("inserts across columns on valid Polling drop and rejects unconfigured Polling", async () => {
  rows[2] = task("c", { polling: { ...defaultPolling(), config: { pr_id: "123", login: "reviewer", interval_seconds: 60, conditions: ["new_commit"] } } });
  render(<App />);
  const dataTransfer = await startDrag();
  const pollingTarget = () => screen.getByText("Polling", { selector: "[data-drop-status]" });
  dragEvent(pollingTarget(), "dragover", 5, dataTransfer);
  dragEvent(pollingTarget(), "drop", 5, dataTransfer);
  await waitFor(() => expect(rows.find(row => row.id === "c")?.column).toBe("polling"));
  await waitFor(() => expect(card("c").getAttribute("aria-busy")).toBe("false"));
  expect(writes[0].body).toEqual({ expected_version: 1, column: "polling", keep_position: true });
  dragEvent(card("a"), "dragstart", 5, dataTransfer);
  dragEvent(pollingTarget(), "dragover", 5, dataTransfer);
  dragEvent(pollingTarget(), "drop", 5, dataTransfer);
  await screen.findByRole("tab", { name: "Polling", selected: true });
  expect(writes).toHaveLength(1);
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
});

it("keeps Polling when inserting between TODO rows and preserves the position on a status change", async () => {
  rows[2] = task("c", { column: "polling" });
  render(<App />);
  const dataTransfer = await startDrag();
  const list = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(list, "dragover", 160, dataTransfer);
  dragEvent(list, "drop", 160, dataTransfer);
  await waitFor(() => expect(order()).toEqual(["a", "c", "b"]));
  expect(writes[0]).toEqual({path: "/v1/tasks/c/reorder", body: {expected_version: 1, column: "polling", before_task_id: "b"}});
  const again = await startDrag();
  const todo = screen.getByText("TODO", {selector: "[data-drop-status]"});
  dragEvent(todo, "drop", 5, again);
  await waitFor(() => expect(rows.find(row => row.id === "c")?.column).toBe("todo"));
  act(() => invalidate());
  await waitFor(() => expect(order()).toEqual(["a", "c", "b"]));
  expect(writes[1].body).toMatchObject({column: "todo", keep_position: true});
});

it("reorders an existing Polling card even when its stored configuration needs attention", async () => {
  rows = rows.map((t) => ({ ...t, column: "polling", polling: defaultPolling() }));
  render(<App />);
  const dataTransfer = await startDrag();
  const column = screen.getByRole("region", { name: "Active tasks" });
  dragEvent(column, "dragover", 110, dataTransfer);
  dragEvent(column, "drop", 110, dataTransfer);
  await waitFor(() => expect(order("Polling")).toEqual(["c", "a", "b"]));
  expect(writes).toHaveLength(1);
  expect(screen.queryByRole("tab", { name: "Polling" })).toBeNull();
});

it.each(["held", "rejected"])(
  "keeps optimistic ordering when the server rank includes an unseen card and reconciliation is %s",
  async (readState) => {
    render(<App />);
    const move = deferred<Reply>();
    heldMove = move.promise;
    const dataTransfer = await startDrag();
    const column = screen.getByRole("region", { name: "Active tasks" });
    dragEvent(column, "dragover", 110, dataTransfer);
    dragEvent(column, "drop", 110, dataTransfer);
    expect(order()).toEqual(["c", "a", "b"]);

    // A source creates a card while the browser's snapshot is frozen. The
    // server's moved-card rank now differs from the visible optimistic ranks.
    const saved = task("c", {
      title: "Server C",
      description: "Updated on the server",
      version: 2,
      position: 2048,
    });
    rows = [
      task("0", { title: "New source task", position: 1024 }),
      saved,
      task("a", { position: 3072 }),
      task("b", { position: 4096 }),
    ];
    const snapshot = deferred<Reply>();
    heldRead = snapshot.promise;
    await act(async () => move.resolve(reply(saved)));
    expect(card("c").getAttribute("aria-busy")).toBe("false");
    expect(screen.getByText("Server C")).toBeTruthy();
    const search = screen.getByRole("textbox", { name: "Search tasks" });
    fireEvent.change(search, { target: { value: "Updated on the server" } });
    expect(order()).toEqual(["c"]);
    fireEvent.change(search, { target: { value: "" } });
    expect(order()).toEqual(["c", "a", "b"]);

    if (readState === "rejected") {
      await act(async () => snapshot.resolve(reply({ error: "Snapshot unavailable" }, 503)));
      expect(order()).toEqual(["c", "a", "b"]);
      heldRead = null;
      act(() => invalidate());
    } else {
      await act(async () => snapshot.resolve(reply(rows)));
    }
    await screen.findByText("New source task");
    expect(order()).toEqual(["0", "c", "a", "b"]);
  },
);

it("uses the full linked card for midpoint insertion", async () => {
  rows = rows.map(row => ({ ...row, thread_id: `chat-${row.id}` }));
  render(<App />);
  await startDrag();
  fireEvent.dragEnd(card("c"));
  ["a", "c"].forEach((id, i) => vi.mocked(card(id).closest(".card-with-link")!.getBoundingClientRect).mockReturnValue({
    top: 100 + i * 200, height: 110, bottom: 210 + i * 200,
    width: 200, left: 0, right: 200, x: 0, y: 100 + i * 200, toJSON() {},
  }));
  const dataTransfer = transfer();
  dragEvent(card("c"), "dragstart", 320, dataTransfer);
  dragEvent(screen.getByRole("region", { name: "Active tasks" }), "dragover", 145, dataTransfer);
  expect(order()).toEqual(["placeholder", "a", "b"]);
  expect(screen.getByLabelText("Drop task here").style.minHeight).toBe("");
});

it("offers an empty destination in the toolbar and keeps status headings out of the list", async () => {
  render(<App />);
  const dataTransfer = await startDrag();
  expect(document.querySelector(".board .column-heading")).toBeNull();
  const targets = screen.getByRole("group", { name: "Move task to status" });
  const inbox = within(targets).getByText("Inbox");
  dragEvent(inbox, "dragover", 5, dataTransfer);
  expect(inbox.classList.contains("drop-active")).toBe(true);
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  dragEvent(inbox, "drop", 5, dataTransfer);
  await waitFor(() => expect(rows.find(row => row.id === "c")?.column).toBe("inbox"));
  expect(writes).toHaveLength(1);
});

it("offers hidden Done in place of its toggle and moves without revealing the column", async () => {
  render(<App />);
  const toggle = screen.getByRole("button", { name: "Show Done" });
  const dataTransfer = await startDrag();
  const target = screen.getByRole("button", { name: "Drop task in Done" });
  expect(target).toBe(toggle);
  expect(screen.queryByRole("region", { name: "Done column" })).toBeNull();
  dragEvent(target, "dragover", 5, dataTransfer);
  expect(target.classList.contains("drop-active")).toBe(true);
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  dragEvent(target, "drop", 5, dataTransfer);
  await waitFor(() => expect(rows.find(t => t.id === "c")?.column).toBe("done"));
  expect(writes).toEqual([{ path: "/v1/tasks/c/move", body: { expected_version: 1, column: "done", keep_position: true } }]);
  expect(screen.queryByRole("region", { name: "Done column" })).toBeNull();
  expect(screen.getByRole("button", { name: "Show Done" })).toBe(toggle);
  expect(window.localStorage.getItem("codex-tg.show-done")).not.toBe("true");
});
it("restores the Done toggle after cancellation without moving or changing visibility", async () => {
  render(<App />);
  const dataTransfer = await startDrag();
  const target = screen.getByRole("button", { name: "Drop task in Done" });
  dragEvent(target, "dragover", 5, dataTransfer);
  fireEvent.keyDown(window, { key: "Escape" });
  dragEvent(target, "drop", 5, dataTransfer);
  expect(writes).toHaveLength(0);
  expect(screen.getByRole("button", { name: "Show Done" })).toBe(target);
  expect(order()).toEqual(["a", "b", "c"]);
});
it("rolls back a failed hidden Done drop and keeps the error actionable", async () => {
  render(<App />);
  const move = deferred<Reply>(); heldMove = move.promise;
  const dataTransfer = await startDrag();
  const target = screen.getByRole("button", { name: "Drop task in Done" });
  dragEvent(target, "dragover", 5, dataTransfer);
  dragEvent(target, "drop", 5, dataTransfer);
  await act(async () => move.resolve(reply({ error: "Move rejected" }, 409)));
  expect(order()).toEqual(["a", "b", "c"]);
  expect(screen.getByRole("alert").textContent).toContain("retry your move");
  expect(screen.queryByRole("region", { name: "Done column" })).toBeNull();
});
it("keeps an expanded Done column and its Hide Done toggle during drag", async () => {
  window.localStorage.setItem("codex-tg.show-done", "true");
  render(<App />);
  const dataTransfer = await startDrag();
  expect(screen.getByRole("region", { name: "Done column" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Hide Done" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Drop task in Done" })).toBeNull();
  dragEvent(screen.getByRole("region", { name: "Done column" }), "drop", 5, dataTransfer);
  await waitFor(() => expect(rows.find(t => t.id === "c")?.column).toBe("done"));
  expect(screen.getByRole("region", { name: "Done column" })).toBeTruthy();
  expect(window.localStorage.getItem("codex-tg.show-done")).toBe("true");
});

it("uses a whole-card pointer overlay, ignores tiny motion, and saves one drop without a click-through", async () => {
  rows[2] = task("c", { thread_id: "chat-c", source_url: "https://a.yandex-team.ru/review/42" });
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  const column = screen.getByRole("region", { name: "Active tasks" });
  vi.spyOn(card("a").closest(".board-row")!, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 350, 200, 80));
  hitTarget = column;
  fireEvent.pointerDown(card("c"), { pointerId: 7, button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 22, clientY: 322 });
  expect(document.querySelector('.drag-preview')).toBeNull();
  expect(screen.queryByLabelText("Drop task here")).toBeNull();
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 40, clientY: 340 });
  const overlay = document.querySelector('.drag-preview')!;
  expect(overlay.querySelector('.board-row-fields .row-ticket')).not.toBeNull();
  expect(overlay.querySelector('[data-task-id]')).toBeNull();
  expect(overlay.getAttribute('aria-hidden')).toBe('true');
  expect(overlay.querySelector('[role="combobox"]')?.textContent).toContain("Normal");
  expect(order()).toEqual(["placeholder", "a", "b"]);
  fireEvent.pointerUp(window, { pointerId: 7, clientX: 40, clientY: 340 });
  await waitFor(() => expect(writes).toHaveLength(1));
  fireEvent.click(card("c"), { detail: 1 });
  expect(new URLSearchParams(window.location.search).has('task')).toBe(false);
  await waitFor(() => expect(document.querySelector('.drag-preview')).toBeNull());
  expect(rows.find(t => t.id === "c")?.column).toBe("todo");
});

it("does not save a new status when targets expand beneath a horizontal grab", async () => {
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  const button = card("c");
  vi.spyOn(button.closest(".board-row")!, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 300, 600, 40));
  fireEvent.pointerDown(button, { pointerId: 7, button: 0, clientX: 80, clientY: 320 });
  hitTarget = screen.getByRole("region", { name: "Active tasks" });
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 90, clientY: 320 });
  expect(document.querySelector(".drag-preview")).toBeTruthy();
  fireEvent.pointerUp(window, { pointerId: 7, clientX: 90, clientY: 320 });
  await waitFor(() => expect(document.querySelector(".drag-preview")).toBeNull());
  expect(writes).toHaveLength(0);
});

it("retargets a landing when a lane moves between React renders", async () => {
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  const frames = new Map<number, FrameRequestCallback>();
  let frameID = 0;
  vi.spyOn(window, "requestAnimationFrame").mockImplementation(callback => {
    frames.set(++frameID, callback);
    return frameID;
  });
  vi.spyOn(window, "cancelAnimationFrame").mockImplementation(id => { frames.delete(id); });
  const surface = card("c").closest<HTMLElement>(".card-with-link")!;
  let top = 320;
  vi.spyOn(surface, "getBoundingClientRect").mockImplementation(() => new DOMRect(0, top, 200, 80));
  fireEvent.pointerDown(card("c"), { pointerId: 7, button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 40, clientY: 340 });
  const overlay = document.querySelector<HTMLElement>(".drag-preview")!;
  const animate = vi.fn((_frames: Keyframe[]) => ({ cancel: vi.fn(), onfinish: null as (() => void) | null }));
  overlay.animate = animate as unknown as typeof overlay.animate;
  fireEvent.keyDown(window, { key: "Escape" });
  expect(animate.mock.lastCall?.[0].at(-1)?.top).toBe("320px");

  top = 200;
  const [id, redraw] = [...frames.entries()].at(-1)!;
  frames.delete(id);
  act(() => redraw(performance.now()));
  expect(animate.mock.lastCall?.[0].at(-1)?.top).toBe("200px");
  act(() => animate.mock.results.at(-1)?.value.onfinish?.());
  expect(overlay.isConnected).toBe(false);
  expect(frames.size).toBe(0);
  expect(writes).toHaveLength(0);
});

it.each(["pointercancel", "blur", "Escape"])("cancels a pointer gesture on %s without saving or leaving an overlay", async reason => {
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  hitTarget = screen.getByRole("region", { name: "Active tasks" });
  fireEvent.pointerDown(card("c"), { pointerId: 3, button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 3, clientX: 40, clientY: 340 });
  expect(document.querySelector('.drag-preview')).not.toBeNull();
  if (reason === 'Escape') fireEvent.keyDown(window, { key: 'Escape' });
  else if (reason === 'blur') fireEvent.blur(window);
  else fireEvent.pointerCancel(window, { pointerId: 3 });
  fireEvent.pointerUp(window, { pointerId: 3 });
  await waitFor(() => expect(document.querySelector('.drag-preview')).toBeNull());
  expect(order()).toEqual(["a", "b", "c"]);
  expect(writes).toEqual([]);
});

it("lets touch scroll over the card body and starts touch dragging only from its existing grip", async () => {
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  hitTarget = screen.getByRole("region", { name: "Active tasks" });
  fireEvent.pointerDown(card("c"), { pointerId: 3, pointerType: 'touch', button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 3, clientX: 40, clientY: 340 });
  expect(document.querySelector('.drag-preview')).toBeNull();
  fireEvent.pointerDown(card("c").querySelector('.card-grip')!, { pointerId: 3, pointerType: 'touch', button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 3, clientX: 40, clientY: 340 });
  expect(document.querySelector('.drag-preview')).not.toBeNull();
  fireEvent.pointerCancel(window, { pointerId: 3 });
  await waitFor(() => expect(document.querySelector('.drag-preview')).toBeNull());
  expect(writes).toEqual([]);
});

it("ignores another pointer and cancels release outside the board", async () => {
  render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  hitTarget = screen.getByRole("region", { name: "Active tasks" });
  fireEvent.pointerDown(card("c"), { pointerId: 7, button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 40, clientY: 340 });
  fireEvent.pointerCancel(window, { pointerId: 8 });
  fireEvent.pointerUp(window, { pointerId: 8 });
  expect(document.querySelector('.drag-preview')).not.toBeNull();
  expect(writes).toEqual([]);
  hitTarget = null;
  fireEvent.pointerUp(window, { pointerId: 7, clientX: 800, clientY: 500 });
  await waitFor(() => expect(document.querySelector('.drag-preview')).toBeNull());
  expect(order()).toEqual(["a", "b", "c"]);
  expect(writes).toEqual([]);
});

it("removes the pointer overlay and global drag state on unmount", async () => {
  const view = render(<App />);
  await screen.findByRole("button", { name: /Task c/ });
  hitTarget = screen.getByRole("region", { name: "Active tasks" });
  fireEvent.pointerDown(card("c"), { pointerId: 7, button: 0, clientX: 20, clientY: 320 });
  fireEvent.pointerMove(window, { pointerId: 7, clientX: 40, clientY: 340 });
  expect(document.querySelector('.drag-preview')).not.toBeNull();
  view.unmount();
  expect(document.querySelector('.drag-preview')).toBeNull();
  expect(document.body.classList.contains('board-dragging')).toBe(false);
  fireEvent.pointerUp(window, { pointerId: 7 });
  expect(writes).toEqual([]);
});

it("groups Done by last entry, filters empty days and rolls labels over at midnight", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  try {
    vi.setSystemTime(new Date(2026, 10, 9, 23, 59));
    rows = [
      task("old", { column: "done", position: 0, done_at: new Date(2026, 10, 8, 18).toISOString() }),
      task("new", { column: "done", position: 99, done_at: new Date(2026, 10, 9, 15).toISOString() }),
      task("morning", { column: "done", position: 1, done_at: new Date(2026, 10, 9, 10).toISOString() }),
      task("unknown", { column: "done" }),
    ];
    window.localStorage.setItem("codex-tg.show-done", "true");
    render(<App />);
    await screen.findByText("Task new");
    expect(order("Done")).toEqual(["new", "morning", "old", "unknown"]);
    const done = screen.getByRole("region", { name: "Done column" });
    const headings = () => within(done).getAllByRole("heading", { level: 3 }).map(e => e.textContent);
    expect(headings()).toEqual(["Today", "Yesterday", "Unknown date"]);
    fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "Task new" } });
    expect(headings()).toEqual(["Today"]);
    vi.setSystemTime(new Date(2026, 10, 10, 0, 1));
    await act(async () => invalidate());
    expect(headings()).toEqual(["Yesterday"]);
  } finally { vi.useRealTimers(); }
});

it("uses the whole expanded Done target without an insertion gap and rolls back its day group", async () => {
  rows.push(task("old", { column: "done", done_at: "2026-10-01T00:00:00Z" }));
  window.localStorage.setItem("codex-tg.show-done", "true");
  const move = deferred<Reply>();
  heldMove = move.promise;
  render(<App />);
  const transfer = await startDrag();
  const done = screen.getByRole("region", { name: "Done column" });
  dragEvent(done, "dragover", 9999, transfer);
  expect(done.classList.contains("done-drop-active")).toBe(true);
  expect(within(done).queryByLabelText("Drop task here")).toBeNull();
  dragEvent(done, "drop", 9999, transfer);
  expect(order("Done")).toEqual(["c", "old"]);
  expect(within(done).getByRole("heading", { name: "Today" })).toBeTruthy();
  await act(async () => move.resolve(reply({ error: "Move rejected" }, 409)));
  expect(order("Done")).toEqual(["old"]);
  expect(within(done).queryByRole("heading", { name: "Today" })).toBeNull();
  expect(writes[0].body.keep_position).toBe(true);
});

it("does not reorder a card within chronological Done and resumes queued refresh", async () => {
  rows = rows.map(t => ({ ...t, column: "done" }));
  window.localStorage.setItem("codex-tg.show-done", "true");
  render(<App />);
  const transfer = await startDrag();
  const reads = () => vi.mocked(fetch).mock.calls.filter(([path]) => path === "/v1/task-cards").length;
  const before = reads();
  const done = screen.getByRole("region", { name: "Done column" });
  dragEvent(done, "dragover", 0, transfer);
  dragEvent(done, "drop", 0, transfer);
  expect(writes).toHaveLength(0);
  expect(order("Done")).toEqual(["a", "b", "c"]);
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
});
