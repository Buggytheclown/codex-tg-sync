// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  within,
  fireEvent,
  screen,
  waitFor,
} from "@testing-library/react";
import { render } from "./testRender";
import { App, TaskCard } from "./App";
import { WorkflowForm } from "./Workflow";
import { TicketControl } from "./TicketControl";
import { PRControl } from "./PRControl";
import { TaskChatDialog } from "./forms";
import { compactTask, defaultPolling, emptyConfig } from "./model";
import type { Task, Polling, TaskEvent } from "./model";
const makeTask = (extra: Partial<Task> = {}): Task => ({
  id: "task-1",
  title: "Review the next revision",
  description: "Check comments",
  column: "todo",
  position: 1,
  thread_id: "thread-1",
  source_url: "",
  source_key: "",
  source_task_id: "",
  config: emptyConfig(),
  version: 1,
  created_at: "",
  updated_at: "",
  requests: [],
  ...extra,
});
function chooseOption(control: HTMLElement, value: string) {
  fireEvent.click(control);
  const names: Record<string, string> = { inbox: "Inbox", todo: "TODO", polling: "Polling", done: "Done", low: "↓ Low", normal: "— Normal", high: "↑ High", pr_merged: "PR merged", merge_checks_failed: "Required merge checks failed" };
  const popup = document.getElementById(control.getAttribute("aria-controls") || "");
  expect(popup).not.toBeNull();
  fireEvent.click(within(popup!).getByRole("option", { name: names[value] }));
}
let rows: Task[], calls: { path: string; method: string; body: unknown }[];
let historyEvents: TaskEvent[];
it("keeps compact task controls above the tabs without an inspector connection footer", async () => {
  rows = [makeTask({ source_key: "arcanum_changes:123" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const panel = screen.getByRole("complementary", { name: "Task details and settings" });
  const detail = within(panel);
  expect(detail.queryByText("TASK DETAILS")).toBeNull();
  expect(panel.querySelector('.detail-title [data-source-kind="feedback"]')).not.toBeNull();
  const column = detail.getByRole("combobox", { name: "Move task" });
  const priority = detail.getByRole("combobox", { name: "Priority" });
  expect(panel.querySelector(".detail-badges")?.contains(column)).toBe(true);
  expect(panel.querySelector(".detail-badges")?.contains(priority)).toBe(true);
  expect(detail.queryByText("Move task")).toBeNull();
  expect(panel.querySelector(".overview-connections")).toBeNull();
  expect(detail.getByRole("button", { name: "Add PR" })).toBeTruthy();
  expect(detail.queryByRole("button", { name: "Add ticket" })).toBeNull();
  for (const tab of ["Polling", "History", "Overview"]) {
    fireEvent.click(detail.getByRole("tab", { name: tab }));
    expect(detail.getByRole("combobox", { name: "Move task" })).toBe(column);
    expect(detail.getByRole("combobox", { name: "Priority" })).toBe(priority);
  }
  chooseOption(column, "inbox");
  await waitFor(() => expect(rows[0].column).toBe("inbox"));
});
it("shows long descriptions without collapse controls and preserves editing and autosave", async () => {
  rows = [makeTask({ description: "A long description\n".repeat(40) })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const description = await screen.findByLabelText("Description");
  expect((description as HTMLTextAreaElement).value).toBe(rows[0].description);
  expect(screen.queryByRole("button", { name: /Развернуть описание|Свернуть описание/ })).toBeNull();
  expect(screen.queryByText(/Ниже есть продолжение/)).toBeNull();
  expect(calls.every(call => call.method === "GET")).toBe(true);
  fireEvent.change(description, { target: { value: "Edited long description" } });
  fireEvent.blur(description);
  await waitFor(() => expect(rows[0].description).toBe("Edited long description"));
  expect(description).toBe(screen.getByLabelText("Description"));
});
it("shows the same source icon on a renamed source and its generated card", async () => {
  rows = [makeTask({ id: "source-review", title: "Renamed source", polling: { ...defaultPolling("pr_review_source"), action: { type: "create_task", child_definition: { title: "Child", description: "", config: emptyConfig() } } } }), makeTask({ id: "child", title: "Custom child", source_task_id: "source-review", source_key: "legacy-event" })];
  render(<App />);
  const source = await screen.findByRole("button", { name: /Renamed source/ });
  expect(source.querySelector('[data-source-kind="review"]')).not.toBeNull();
  const card = screen.getByRole("button", { name: /TASK Custom child/ });
  expect(card.querySelector('.card-title strong [data-source-kind="review"]')).not.toBeNull();
  expect(calls.every(c => c.method === "GET")).toBe(true);
});
it("prefixes only source-derived review and feedback titles, leaving ordinary tasks unmarked", async () => {
  rows = [makeTask({ id: "review", source_key: "arcanum_review:123" }),
    makeTask({ id: "feedback", title: "Feedback", source_key: "arcanum_changes:456" }),
    makeTask({ id: "ordinary", title: "PR review with comments", source_url: "https://a.yandex-team.ru/review/789" })];
  render(<App />);
  const ordinary = await screen.findByRole("button", { name: /TASK PR review with comments/ });
  expect(ordinary.querySelector(".origin-icon")).toBeNull();
  for (const [id, kind] of [["review", "review"], ["feedback", "feedback"]]) {
    const card = document.querySelector(`[data-task-id="${id}"]`)!;
    expect(card.querySelector(`.card-title strong [data-source-kind="${kind}"]`)).not.toBeNull();
  }
  fireEvent.click(ordinary);
  await screen.findByLabelText("Title");
  expect(document.querySelector(".detail-title .origin-icon")).toBeNull();
});
it("fences changed chat bindings without losing the replacement draft", async () => {
  const task = makeTask();
  const link = vi.fn(async () => task);
  const view = render(<TaskChatDialog task={task} busy={false} onLink={link} onClose={vi.fn()} />);
  const input = screen.getByLabelText("Chat ID or link");
  fireEvent.change(input, { target: { value: "draft-chat" } });
  view.rerender(<TaskChatDialog task={{ ...task, version: 2, thread_id: "external-chat" }} busy={false} onLink={link} onClose={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Link chat" }));
  expect(link).not.toHaveBeenCalled();
  expect((input as HTMLInputElement).value).toBe("draft-chat");
  fireEvent.click(screen.getByRole("button", { name: "Reload latest chat" }));
  expect((input as HTMLInputElement).value).toBe("external-chat");
});
it("keeps chat input typed while a replacement save is pending", async () => {
  const task = makeTask();
  let resolve!: (value: Task) => void;
  const held = new Promise<Task>(done => { resolve = done; });
  const link = vi.fn(() => held), close = vi.fn();
  const view = render(<TaskChatDialog task={task} busy={false} onLink={link} onClose={close} />);
  const input = screen.getByLabelText("Chat ID or link");
  fireEvent.change(input, { target: { value: "submitted-chat" } });
  fireEvent.click(screen.getByRole("button", { name: "Link chat" }));
  fireEvent.change(input, { target: { value: "later-chat" } });
  const saved = { ...task, version: 2, thread_id: "submitted-chat" };
  view.rerender(<TaskChatDialog task={saved} busy={false} onLink={link} onClose={close} />);
  resolve(saved);
  await waitFor(() => expect(link).toHaveBeenCalledOnce());
  expect(close).not.toHaveBeenCalled();
  expect((input as HTMLInputElement).value).toBe("later-chat");
});
it("keeps PR in Overview and the ticket control on the card", async () => {
  rows = [makeTask({ linked_pr_id: "123", thread_id: "", ticket_url: "" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const panel = screen.getByRole("complementary", { name: "Task details and settings" });
  const detail = within(panel);
  const pr = screen.getByRole("link", { name: "Arcanum PR #123" });
  expect(pr.closest(".card-controls")).toBeNull();
  expect(detail.getByRole("link", { name: "Arcanum PR #123" })).toBe(pr);
  expect(detail.queryByRole("list", { name: "Task references" })).toBeNull();
  expect(screen.getByRole("button", { name: "Add ticket" }).classList.contains("connection-empty")).toBe(true);
});
it("offers a quiet Add PR action in details when no Arcanum PR is linked", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  expect(screen.getByRole("button", { name: "Add PR" }).classList.contains("connection-empty")).toBe(true);
  expect(calls.every(c => c.method === "GET")).toBe(true);
});
it("adds, edits and removes a PR from details while preserving the task settings", async () => {
  const original = makeTask({ ticket_url: "https://st.yandex-team.ru/TASK-456", config: { ...emptyConfig(), initial_prompt: "Keep this prompt" }, polling: defaultPolling() });
  rows = [original];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Add PR" }));
  expect(calls.every(c => c.method === "GET")).toBe(true);
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  await screen.findByRole("link", { name: "Arcanum PR #123" });
  expect(rows[0]).toMatchObject({ thread_id: original.thread_id, config: original.config, ticket_url: original.ticket_url, polling: original.polling, linked_pr_id: "123", source_url: original.source_url });
  expect(calls.find(c => c.path.endsWith("/pr-link"))?.body).toEqual({ expected_version: 1, pr: "https://a.yandex-team.ru/review/123" });
  fireEvent.click(screen.getByRole("button", { name: "Edit PR" }));
  expect((screen.getByLabelText("PR ID or URL") as HTMLInputElement).value).toBe("https://a.yandex-team.ru/review/123");
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "https://arcanum.yandex-team.ru/review/124" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  await screen.findByRole("link", { name: "Arcanum PR #124" });
  fireEvent.click(screen.getByRole("button", { name: "Edit PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  await screen.findByRole("button", { name: "Add PR" });
  expect(rows[0].linked_pr_id).toBe("");
});
it("serializes a PR change after a pending owned Overview save", async () => {
  const task = makeTask({ linked_pr_id: "123" });
  rows = [task];
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>(done => { resolve = done; });
  vi.mocked(fetch).mockImplementation((path, options) => {
    if (options?.method === "PATCH" && JSON.parse(options.body as string).source_url === task.source_url) {
      calls.push({ path: String(path), method: "PATCH", body: JSON.parse(options.body as string) });
      return held;
    }
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.change(title, { target: { value: "Saved Overview title" } });
  fireEvent.blur(title);
  await waitFor(() => expect(calls.filter(c => c.method === "PATCH")).toHaveLength(1));
  fireEvent.click(screen.getByRole("button", { name: "Edit PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "124" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  rows = [{ ...task, title: "Saved Overview title", version: 2 }];
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
  await waitFor(() => expect(rows[0].linked_pr_id).toBe("124"));
  expect(rows[0].title).toBe("Saved Overview title");
  expect(calls.find(c => c.path.endsWith("/pr-link"))?.body).toMatchObject({ expected_version: 2 });
});
it("keeps the PR draft across Overview tabs and cancels without saving", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Add PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "456" } });
  fireEvent.click(document.querySelector(".task-card")!);
  fireEvent.click(detail.getByRole("tab", { name: "History" }));
  fireEvent.click(detail.getByRole("tab", { name: "Overview" }));
  expect((screen.getByLabelText("PR ID or URL") as HTMLInputElement).value).toBe("456");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(calls.every(c => c.method === "GET")).toBe(true);
});
it("refuses a PR save if the server changed before the versioned link write", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Add PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "123" } });
  rows[0] = { ...rows[0], linked_pr_id: "789", version: 2 };
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  await screen.findByRole("button", { name: "Reload latest PR" });
  expect(calls.some(c => c.method === "PATCH")).toBe(false);
  expect((screen.getByLabelText("PR ID or URL") as HTMLInputElement).value).toBe("123");
  fireEvent.click(screen.getByRole("button", { name: "Reload latest PR" }));
  expect((screen.getByLabelText("PR ID or URL") as HTMLInputElement).value).toContain("789");
});
it.each(["javascript:alert(1)", "https://evil.example/review/123", "https://user:pass@a.yandex-team.ru/review/123", "0"])("rejects invalid PR input %s without saving", async value => {
  const save = vi.fn();
  render(<PRControl task={makeTask()} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Add PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
});
it("retains PR typing during a pending save and fences concurrent link changes", async () => {
  const task = makeTask({ linked_pr_id: "123" });
  let resolve!: (value: Task) => void;
  const held = new Promise<Task>(done => { resolve = done; });
  const save = vi.fn(() => held);
  const view = render(<PRControl task={task} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit PR" }));
  const input = screen.getByLabelText("PR ID or URL");
  fireEvent.change(input, { target: { value: "124" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  fireEvent.change(input, { target: { value: "125" } });
  const saved = { ...task, linked_pr_id: "124", version: 2 };
  view.rerender(<PRControl task={saved} busy={false} onSave={save} />);
  resolve(saved);
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest PR" })).toBeNull());
  expect((input as HTMLInputElement).value).toBe("125");
  view.rerender(<PRControl task={{ ...saved, linked_pr_id: "126", version: 3 }} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  expect(save).toHaveBeenCalledOnce();
  expect((input as HTMLInputElement).value).toBe("125");
});
it("edits a linked Codex chat from its card and keeps the selected task", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Edit Codex chat" }));
  const chat = screen.getByLabelText("Chat ID or link") as HTMLInputElement;
  expect(chat.value).toBe("thread-1");
  fireEvent.change(chat, { target: { value: "codex://threads/replacement-chat" } });
  expect(chat.value).toBe("codex://threads/replacement-chat");
  fireEvent.click(screen.getByRole("button", { name: rows[0].thread_id ? "Save chat" : "Link chat" }));
  await waitFor(() => expect(rows[0].thread_id).toBe("replacement-chat"));
  expect(screen.getByRole("link", { name: "Open in Codex ↗" }).getAttribute("href")).toBe("codex://threads/replacement-chat");
  expect(detail.queryByRole("textbox", { name: "Chat ID or link" })).toBeNull();
});
it("shows the branded ticket link in the compact footer without loading details", async () => {
  rows = [makeTask({ linked_pr_id: "123", ticket_url: "https://st.yandex-team.ru/TASK-456" })];
  render(<App />);
  await screen.findByRole("link", { name: "Open Arcanum PR #123" });
  expect(screen.queryByRole("link", { name: "Arcanum PR #123" })).toBeNull();
  const ticket = screen.getByRole("link", { name: "TASK-456" });
  expect(ticket.querySelector(".service-icon")).not.toBeNull();
  const edit = screen.getByRole("button", { name: "Edit ticket" });
  expect(edit.closest("a")).toBeNull();
  fireEvent.click(edit);
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "TASK-789" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await screen.findByRole("link", { name: "TASK-789" });
  expect(rows[0].linked_pr_id).toBe("");
  expect(screen.queryByLabelText("Title")).toBeNull();
  expect(calls.some(c => c.path === "/v1/tasks/task-1" && c.method === "GET")).toBe(false);
});
it("updates the open inspector when saving a different ticket clears the PR", async () => {
  rows = [makeTask({ linked_pr_id: "123", ticket_url: "https://st.yandex-team.ru/TASK-456" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const detail = within(await screen.findByRole("complementary", { name: "Task details and settings" }));
  await detail.findByRole("link", { name: "Arcanum PR #123" });
  fireEvent.click(screen.getByRole("button", { name: "Edit ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "TASK-789" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await detail.findByRole("button", { name: "Add PR" });
  expect(detail.queryByRole("link", { name: "Arcanum PR #123" })).toBeNull();
});
it("shows why PR auto-linking paused in the sync tooltip", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  const notice = "PR auto-linking paused while the personal PR lists are incomplete.";
  vi.mocked(fetch).mockImplementation(async (path, options) => path === "/v1/personal-prs"
    ? { ok: true, status: 200, json: async () => ({
      outgoing: { status: "current", items: [] }, assigned: { status: "error", items: [] }, ticket_match_notice: notice,
    }) } as Response
    : original(path, options));
  render(<App />);
  const indicator = await screen.findByRole("img", { name: "Board sync needs attention" });
  expect(within(screen.getByRole("main")).queryByText(notice)).toBeNull();
  expect(screen.queryByText("Live")).toBeNull();
  act(() => indicator.focus());
  const tooltip = await screen.findByRole("tooltip");
  expect(within(tooltip).getByText(notice)).toBeTruthy();
  expect(within(tooltip).getByText("Assigned PR list is unavailable.")).toBeTruthy();
});
it("keeps a failed card read visible through stream reconnection and clears it on recovery", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  let stream: MockEventSource;
  class MockEventSource {
    onopen = () => {};
    onerror = () => {};
    constructor() { stream = this; }
    addEventListener() {}
    close() {}
  }
  vi.stubGlobal("EventSource", MockEventSource);
  let offline = true;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/v1/personal-prs") return { ok: true, json: async () => ({
      outgoing: { status: "disabled", items: [] }, assigned: { status: "disabled", items: [] },
    }) } as Response;
    if (path === "/v1/task-cards" && offline) throw new Error("Daemon unavailable");
    return original(path, options);
  });
  render(<App />);
  const indicator = await screen.findByRole("img", { name: "Board sync needs attention" });
  act(() => indicator.focus());
  const tooltip = await screen.findByRole("tooltip");
  act(() => stream!.onopen());
  await within(tooltip).findByText(/Daemon unavailable/);
  expect(indicator.getAttribute("data-status")).toBe("warning");
  expect(within(screen.getByRole("main")).queryByText(/Daemon unavailable/)).toBeNull();
  offline = false;
  fireEvent(window, new Event("focus"));
  await screen.findByRole("img", { name: "Board sync connected" });
  await screen.findByRole("button", { name: /TASK Review the next revision/ });
  act(() => stream!.onerror());
  expect(await within(tooltip).findByText(/Reconnecting/)).toBeTruthy();
});
it.each(["inProgress", "in_progress", "running", "completed", "failed", "interrupted", ""])("moves %s execution feedback to the Codex icon", status => {
  const task = compactTask(makeTask({ execution: { last_seen_turn_status: status } }));
  const { container } = render(<TaskCard task={task} selected={false} onSelect={() => {}} />);
  const link = screen.getByRole("link", { name: "Open in Codex ↗" });
  expect(link.querySelector(".codex-logo")).not.toBeNull();
  const running = ["inProgress", "in_progress", "running"].includes(status);
  expect(!!within(link).queryByRole("status", { name: "Codex running" })).toBe(running);
  expect(container.querySelector(".task-card .execution")).toBeNull();
  expect(link.textContent).not.toContain("Open in Codex");
  expect(screen.queryByText("Completed")).toBeNull();
});
it("shows one status for all pollers and a countdown only in Polling", () => {
  const task = compactTask(makeTask({ column: "polling", polling: defaultPolling("cron") }));
  const rules = [
    { type: "cron", next_scheduled_at: new Date(Date.now() + 42 * 60_000).toISOString() },
    { type: "pr_wait", condition_groups: [["request_changes"], ["merge_checks_failed"]] },
    { type: "pr_wait", condition_groups: [["pr_merged"]] },
  ];
  const polling = { ...task.polling!, problem: "", rules };
  const { rerender } = render(<TaskCard task={{ ...task, polling }} selected={false} onSelect={() => {}} />);
  const card = screen.getByRole("button", { name: /Review the next revision/ });
  expect(within(card).getByText("Active")).toBeTruthy();
  expect(within(card).getByText("in 42 min")).toBeTruthy();
  expect(within(card).getByText("Request changes or Failed merge checks")).toBeTruthy();
  expect(within(card).getByText("PR merged")).toBeTruthy();
  rerender(<TaskCard task={{ ...task, column: "todo", polling }} selected={false} onSelect={() => {}} />);
  expect(within(card).getByText("Paused")).toBeTruthy();
  expect(within(card).queryByText("in 42 min")).toBeNull();
  expect(within(card).getByText("PR merged")).toBeTruthy();
});
it("renders an unlinked Codex icon as an accessible attachment action", () => {
  const task = compactTask(makeTask({ thread_id: "" }));
  const open = vi.fn();
  render(<TaskCard task={task} selected={false} onSelect={() => {}} onLink={async () => makeTask()} />);
  const link = screen.getByRole("button", { name: "Link Codex: no chat linked" });
  expect(link.querySelector(".codex-logo")).not.toBeNull();
  expect(link.querySelector(".codex-add")).not.toBeNull();
  expect(link.textContent).not.toContain("Link Codex");
  link.addEventListener("click", open);
  fireEvent.click(link);
  expect(open).toHaveBeenCalledOnce();
  expect(screen.getByLabelText("Chat ID or link")).toBeTruthy();
});
it("saves header priority from the Gravity popup without dismissing details", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  const priority = detail.getByRole("combobox", { name: "Priority" });
  fireEvent.click(priority);
  const option = screen.getByRole("option", { name: "↑ High" });
  fireEvent.pointerDown(option, { button: 0 });
  fireEvent.click(option);
  await waitFor(() => expect(rows[0].priority).toBe("high"));
  expect(detail.getByLabelText("Title")).toBeTruthy();
  await waitFor(() => expect(priority.textContent).toContain("High"));
  chooseOption(priority, "low");
  await waitFor(() => expect(rows[0].priority).toBe("low"));
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(2);
  expect(rows[0].title).toBe("Review the next revision");
});
it("closes only the chat dialog on Escape and discards its unsaved draft", async () => {
  rows = [makeTask({ thread_id: "" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const open = () => fireEvent.click(screen.getByRole("button", { name: "Link Codex: no chat linked" }));
  open();
  const dialog = within(screen.getByRole("dialog", { name: "Link chat" }));
  const field = dialog.getByRole("textbox", { name: "Chat ID or link" });
  fireEvent.change(field, { target: { value: "draft" } });
  fireEvent.keyDown(field, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByLabelText("Title")).toBeTruthy();
  expect(calls.some(call => call.method === "POST")).toBe(false);
  open();
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: "Chat ID or link" }).value).toBe("");
});

it("shows provenance as a list below Description only in Overview", async () => {
  rows = [makeTask({ source_url: "https://review.example/123", source_task_id: "source-1" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  const references = detail.getByRole("list", { name: "Task references" });
  expect(within(references).getAllByRole("listitem")).toHaveLength(2);
  expect(detail.getByLabelText("Description").compareDocumentPosition(references) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(references).getByRole("link", { name: "Open source ↗" }).getAttribute("href")).toBe("https://review.example/123");
  expect(within(references).getByRole("link", { name: "Created by source" }).getAttribute("href")).toBe("?task=source-1");
  for (const tab of ["Polling", "History"]) {
    fireEvent.click(detail.getByRole("tab", { name: tab }));
    expect(detail.queryByRole("list", { name: "Task references" })).toBeNull();
    expect(detail.queryByRole("link", { name: "Created by source" })).toBeNull();
  }
  fireEvent.click(detail.getByRole("tab", { name: "Overview" }));
  expect(detail.getByRole("list", { name: "Task references" })).toBe(references);
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("places the editable title in the shared heading above all three tabs", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title") as HTMLTextAreaElement;
  const heading = title.closest(".detail-heading");
  expect(heading).not.toBeNull();
  expect(title.form).toBe((screen.getByLabelText("Description") as HTMLTextAreaElement).form);
  for (const tab of ["Polling", "History", "Overview"]) {
    fireEvent.click(screen.getByRole("tab", { name: tab }));
    const current = screen.getByRole("heading", { name: rows[0].title });
    expect(current.closest(".detail-heading")).toBe(heading);
  }
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it.each(["blur", "Enter", "CmdEnter"])("saves the header title with %s through the same Overview form", async trigger => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  expect(title.closest(".detail-heading")).not.toBeNull();
  fireEvent.change(title, { target: { value: "Edited in the header" } });
  if (trigger === "blur") fireEvent.blur(title);
  else fireEvent.keyDown(title, { key: "Enter", metaKey: trigger === "CmdEnter" });
  await waitFor(() => expect(rows[0].title).toBe("Edited in the header"));
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
  expect(rows[0].description).toBe("Check comments");
});
it("keeps empty status groups quiet and offers task creation in the header", async () => {
  render(<App />);
  await screen.findByRole("button", { name: /TASK Review the next revision/ });
  for (const text of ["YOUR WORKSPACE", "Local workspace", "Local task board", "Create tasks as work arrives.", "HOW IT WORKS", "Incoming", "Next up", "Reading a card leaves its state unchanged.", "Prompt rules choose Telegram approval or automatic start.", "Select a card to see its details."]) {
    expect(screen.queryByText(text)).toBeNull();
  }
  expect(within(screen.getByRole("region", { name: "Active tasks" })).queryByRole("heading")).toBeNull();
  expect(screen.getByRole("button", { name: /New task/ })).toBeTruthy();
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("shows a noninteractive empty inspector when no card is selected", async () => {
  render(<App />);
  await screen.findByRole("img", { name: "No task selected" });
  const panel = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  expect(screen.getByRole("img", { name: "No task selected" }).textContent?.trim()).toBe("");
  expect(panel.queryByRole("button")).toBeNull();
  expect(panel.queryByRole("textbox")).toBeNull();
  expect(panel.queryByRole("tab")).toBeNull();
  expect(panel.queryByRole("status")).toBeNull();
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("replaces a selected card directly without dismissing details on the next pointer press", async () => {
  rows.push(makeTask({ id: "task-2", title: "Other task" }));
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByRole("textbox", { name: "Title" });
  const other = screen.getByRole("button", { name: /TASK Other task/ });
  fireEvent(other, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
  expect((screen.getByRole("textbox", { name: "Title" }) as HTMLTextAreaElement).value).toBe("Review the next revision");
  expect(screen.queryByRole("img", { name: "No task selected" })).toBeNull();
  fireEvent.pointerUp(window);
  fireEvent.click(other);
  await screen.findByDisplayValue("Other task");
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("dismisses details with Escape, clears only the task URL parameter and reopens the card", async () => {
  window.history.replaceState(null, "", "/?task=task-1&view=board#queue");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.keyDown(title, { key: "Escape", isComposing: true });
  expect(screen.getByLabelText("Title")).toBeTruthy();
  fireEvent.keyDown(title, { key: "Escape" });
  await screen.findByRole("img", { name: "No task selected" });
  expect(window.location.search).toBe("?view=board");
  expect(window.location.hash).toBe("#queue");
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
  expect(screen.getByRole("button", { name: /TASK Review the next revision/ }).getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(screen.getByRole("button", { name: /TASK Review the next revision/ }));
  await screen.findByLabelText("Title");
  expect(new URLSearchParams(window.location.search).get("task")).toBe("task-1");
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("dismisses on an outside click while preserving inside clicks and destination actions", async () => {
  rows.push(makeTask({ id: "task-2", title: "Other task" }));
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  fireEvent.click(screen.getByLabelText("Description"));
  expect(screen.getByLabelText("Title")).toBeTruthy();
  fireEvent(document.body, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
  await screen.findByRole("img", { name: "No task selected" });
  fireEvent.click(screen.getByRole("button", { name: /TASK Review the next revision/ }));
  await screen.findByLabelText("Title");
  fireEvent.click(screen.getByRole("button", { name: /TASK Other task/ }));
  await screen.findByDisplayValue("Other task");
  expect(new URLSearchParams(window.location.search).get("task")).toBe("task-2");
  fireEvent.click(screen.getByRole("button", { name: "＋ New task" }));
  await screen.findByRole("heading", { name: "New task" });
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.getByRole("heading", { name: "New task" })).toBeTruthy();
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("keeps details selected when opening, choosing and cancelling Gravity selectors", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  for (const name of ["Move task", "Priority"]) {
    const selector = within(screen.getByRole("complementary", { name: "Task details and settings" }))
      .getByRole("combobox", { name });
    fireEvent.click(selector);
    expect(selector.getAttribute("aria-expanded")).toBe("true");
    fireEvent.keyDown(selector, { key: "Escape" });
    expect(screen.getByRole("textbox", { name: "Title" })).toBeTruthy();
    expect(new URLSearchParams(window.location.search).get("task")).toBe("task-1");
  }
  chooseOption(screen.getByRole("combobox", { name: "Move task" }), "inbox");
  await waitFor(() => expect(rows[0].column).toBe("inbox"));
  expect(screen.getByRole("textbox", { name: "Title" })).toBeTruthy();
  expect(new URLSearchParams(window.location.search).get("task")).toBe("task-1");
});
it("blurs and saves Overview on Escape without reopening details when the save completes", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  title.focus();
  fireEvent.change(title, { target: { value: "Saved while dismissed" } });
  fireEvent.keyDown(title, { key: "Escape" });
  await screen.findByRole("img", { name: "No task selected" });
  release();
  await waitFor(() => expect(rows[0].title).toBe("Saved while dismissed"));
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /TASK Saved while dismissed/ }));
  await screen.findByDisplayValue("Saved while dismissed");
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
});
it("retains unsaved Polling settings and its tab when reopening the dismissed card", async () => {
  rows[0].polling = defaultPolling();
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByLabelText("Title");
  fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  const prID = ruleSource();
  fireEvent.change(prID, { target: { value: "456" } });
  fireEvent.keyDown(prID, { key: "Escape" });
  expect(screen.queryByLabelText("PR ID")).toBeNull();
  fireEvent.keyDown(screen.getAllByRole("button", { description: "Rule source" })[0], { key: "Escape" });
  await screen.findByRole("img", { name: "No task selected" });
  fireEvent.click(screen.getByRole("button", { name: /TASK Review the next revision/ }));
  await screen.findByRole("tab", { name: "Polling", selected: true });
  expect((ruleSource() as HTMLInputElement).value).toBe("456");
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("keeps failed Overview drafts reachable after dismissal", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation(async (path, options) => options?.method === "PATCH"
    ? { ok: false, status: 503, json: async () => ({ error: "Overview temporarily unavailable" }) } as Response
    : original(path, options));
  render(<App />);
  const title = await screen.findByLabelText("Title");
  title.focus();
  fireEvent.change(title, { target: { value: "Retained on dismissal" } });
  fireEvent.keyDown(title, { key: "Escape" });
  const reopen = await screen.findByRole("button", { name: "Open failed task" });
  fireEvent.click(reopen);
  await screen.findByRole("button", { name: "Retry overview save" });
  expect((screen.getByLabelText("Title") as HTMLTextAreaElement).value).toBe("Retained on dismissal");
  expect(vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method === "PATCH")).toHaveLength(1);
});
it("retains a source's unsaved child definition across outside dismissal", async () => {
  rows = [makeTask({
    id: "source", title: "PR source", thread_id: "",
    polling: { ...defaultPolling("pr_review_source"), action: {
      type: "create_task", child_definition: { title: "Child task", description: "", config: emptyConfig() },
    } },
  })];
  window.history.replaceState(null, "", "/?task=source");
  render(<App />);
  await screen.findByRole("button", { description: "Task template" });
  sourcePanel("Task template");
  const childTitle = screen.getByLabelText("Task title");
  fireEvent.change(childTitle, { target: { value: "Unsaved child title" } });
  fireEvent(document.body, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
  await screen.findByRole("img", { name: "No task selected" });
  fireEvent.click(screen.getByRole("button", { name: /PR source/ }));
  expect((await screen.findByLabelText("Task title") as HTMLInputElement).value).toBe("Unsaved child title");
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("ignores detail responses that finish after dismissal", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/v1/tasks/task-1") await held;
    return original(path, options);
  });
  render(<App />);
  await screen.findByText("Loading details…");
  fireEvent.keyDown(window, { key: "Escape" });
  release();
  await screen.findByRole("img", { name: "No task selected" });
  await waitFor(() => expect(calls.some(call => call.path === "/v1/tasks/task-1")).toBe(true));
  expect(screen.queryByRole("textbox", { name: "Title" })).toBeNull();
  expect(new URLSearchParams(window.location.search).has("task")).toBe(false);
});
it("autosaves changed Overview fields on blur without an explicit save button or unchanged writes", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  expect(screen.queryByRole("button", { name: "Save overview" })).toBeNull();
  fireEvent.blur(title);
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(0);
  fireEvent.change(title, { target: { value: "Autosaved title" } });
  fireEvent.blur(title);
  await screen.findByText("Overview saved.");
  expect(rows[0].title).toBe("Autosaved title");
  fireEvent.blur(title);
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
  const priority = screen.getByLabelText("Priority");
  chooseOption(priority, "high");
  fireEvent.blur(priority);
  await waitFor(() => expect(rows[0].priority).toBe("high"));
});
it.each(["", "   "])("shows a required-title error and retains the draft when autosaving %j", async value => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value } });
  fireEvent.blur(title);
  await screen.findByText("Enter a title before saving Overview.");
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(0);
  expect((title as HTMLTextAreaElement).value).toBe(value);
});
it.each(["tab", "card"])("serializes Overview edits blurred while saving across a %s switch", async destination => {
  rows.push(makeTask({ id: "task-2", title: "Other task" }));
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  let patches = 0;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH" && ++patches === 1) await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "First saved draft" } });
  fireEvent.blur(title);
  await screen.findByText("Saving overview…");
  fireEvent.change(title, { target: { value: "Latest queued draft" } });
  const description = screen.getByLabelText("Description");
  fireEvent.change(description, { target: { value: "Queued description\nStill multiline" } });
  fireEvent.blur(description);
  if (destination === "tab") fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  else fireEvent.click(screen.getByRole("button", { name: /TASK Other task/ }));
  await waitFor(() => expect(screen.queryByDisplayValue("Latest queued draft")).toBeNull());
  release();
  await waitFor(() => expect(rows[0].title).toBe("Latest queued draft"));
  expect(rows[0].description).toBe("Queued description\nStill multiline");
  expect(calls.filter(call => call.method === "PATCH").map(call => call.body)).toEqual([
    expect.objectContaining({ expected_version: 1, title: "First saved draft" }),
    expect.objectContaining({ expected_version: 2, title: "Latest queued draft" }),
  ]);
  expect(rows[1].title).toBe("Other task");
});
it("keeps a failed Overview draft across navigation and retries explicitly", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let fail = true;
  vi.mocked(fetch).mockImplementation(async (path, options) => options?.method === "PATCH" && fail
    ? { ok: false, status: 503, json: async () => ({ error: "Overview temporarily unavailable" }) } as Response
    : original(path, options));
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "Retained failed draft" } });
  fireEvent.blur(title);
  await screen.findByRole("button", { name: "Retry overview save" });
  const writes = vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method === "PATCH").length;
  fireEvent.focus(title);
  fireEvent.blur(title);
  expect(vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method === "PATCH")).toHaveLength(writes);
  fireEvent.click(screen.getByRole("tab", { name: "History" }));
  fireEvent.click(screen.getByRole("tab", { name: "Overview" }));
  expect((await screen.findByLabelText("Title") as HTMLTextAreaElement).value).toBe("Retained failed draft");
  fail = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry overview save" }));
  await waitFor(() => expect(rows[0].title).toBe("Retained failed draft"));
});
it("retries a failed priority save with Cmd+Enter from the header selector", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let fail = true;
  vi.mocked(fetch).mockImplementation(async (path, options) => options?.method === "PATCH" && fail
    ? { ok: false, status: 503, json: async () => ({ error: "Overview temporarily unavailable" }) } as Response
    : original(path, options));
  render(<App />);
  await screen.findByLabelText("Title");
  const priority = screen.getByRole("combobox", { name: "Priority" });
  chooseOption(priority, "high");
  await screen.findByRole("button", { name: "Retry overview save" });
  fail = false;
  fireEvent.keyDown(priority, { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].priority).toBe("high"));
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
});
it("keeps the first ticket click available during a blur save and serializes its mutation", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.change(title, { target: { value: "Blurred before ticket" } });
  fireEvent.blur(title);
  const add = screen.getByRole("button", { name: "Add ticket" });
  expect((add as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(add);
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  expect(calls.some(call => call.path.endsWith("/ticket") && call.method === "POST")).toBe(false);
  release();
  await waitFor(() => expect(rows[0].ticket_url).toBe("https://st.yandex-team.ru/TASK-123"));
  expect(calls.find(call => call.path.endsWith("/ticket") && call.method === "POST")?.body).toMatchObject({ expected_version: 2 });
  expect(rows[0].title).toBe("Blurred before ticket");
});
it("saves a blur queued during another command after navigating away", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (String(path).endsWith("/priority") && options?.method === "POST") await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  chooseOption(screen.getByLabelText("Priority for Review the next revision"), "low");
  fireEvent.change(title, { target: { value: "Queued while command busy" } });
  fireEvent.blur(title);
  fireEvent.click(screen.getByRole("tab", { name: "History" }));
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(0);
  release();
  await waitFor(() => expect(rows[0].title).toBe("Queued while command busy"));
  expect(rows[0].priority).toBe("low");
  expect(calls.find(call => call.method === "PATCH")?.body).toMatchObject({ expected_version: 2, priority: "low" });
});
it("keeps autosaved text when a workflow save waits for the same task", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  let patches = 0;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH" && ++patches === 1) await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "Autosaved before workflow" } });
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "Autosaved description" } });
  fireEvent.blur(title);
  fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  fireEvent.change(screen.getByLabelText("Initial prompt"), { target: { value: "Workflow draft" } });
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  expect(patches).toBe(1);
  release();
  await waitFor(() => expect(rows[0].config.initial_prompt).toBe("Workflow draft"));
  expect(rows[0].title).toBe("Autosaved before workflow");
  expect(rows[0].description).toBe("Autosaved description");
  expect(calls.filter(call => call.method === "PATCH")[1].body).toMatchObject({ expected_version: 2, title: "Autosaved before workflow", description: "Autosaved description" });
});
it("uses the owned autosave version for the first Move command", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") await held;
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "Moved saved task" } });
  fireEvent.blur(title);
  const move = screen.getByLabelText("Move task");
  expect((move as HTMLButtonElement).disabled).toBe(false);
  chooseOption(move, "inbox");
  expect(calls.some(call => call.path.endsWith("/move") && call.method === "POST")).toBe(false);
  release();
  await waitFor(() => expect(rows[0].column).toBe("inbox"));
  expect(rows[0].title).toBe("Moved saved task");
  expect(calls.find(call => call.path.endsWith("/move") && call.method === "POST")?.body).toMatchObject({ expected_version: 2 });
});
it("does not run a waiting ticket command when autosave fails", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") {
      await held;
      return { ok: false, status: 503, json: async () => ({ error: "Autosave failed before ticket" }) } as Response;
    }
    return original(path, options);
  });
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Unsaved failed title" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Add ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  release();
  fireEvent.click(document.querySelector(".task-card")!);
  await detail.findByRole("button", { name: "Retry overview save" });
  expect(calls.some(call => call.path.endsWith("/ticket") && call.method === "POST")).toBe(false);
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("TASK-123");
});
it("coalesces a repeated blur of a server-normalized title and advances a waiting ticket", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") {
      await held;
      await original(path, options);
      rows = rows.map(task => ({ ...task, title: task.title.trim() }));
      return { ok: true, status: 200, json: async () => rows[0] } as Response;
    }
    return original(path, options);
  });
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "  Normalized title  " } });
  fireEvent.blur(title);
  fireEvent.blur(title);
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Add ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  release();
  await waitFor(() => expect(rows[0].ticket_url).toBe("https://st.yandex-team.ru/TASK-123"));
  expect(rows[0].title).toBe("Normalized title");
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
  expect(calls.find(call => call.path.endsWith("/ticket") && call.method === "POST")?.body).toMatchObject({ expected_version: 2 });
});
it("identifies an old task's failed autosave after selecting another card and restores its draft", async () => {
  rows.push(makeTask({ id: "task-2", title: "Other task" }));
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") {
      await held;
      return { ok: false, status: 503, json: async () => ({ error: "Original task save failed" }) } as Response;
    }
    return original(path, options);
  });
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Keep original draft" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  fireEvent.click(screen.getByRole("button", { name: /TASK Other task/ }));
  await screen.findByDisplayValue("Other task");
  release();
  await screen.findByText("Review the next revision: Original task save failed");
  expect((screen.getByLabelText("Title") as HTMLTextAreaElement).value).toBe("Other task");
  expect(rows[1].version).toBe(1);
  fireEvent.click(screen.getByRole("button", { name: "Open failed task" }));
  expect((await screen.findByLabelText("Title") as HTMLTextAreaElement).value).toBe("Keep original draft");
  expect(screen.getByRole("button", { name: "Retry overview save" })).toBeTruthy();
});
it("keeps Overview a native editable brief while polling diagnostics and frozen requests remain in their tabs", async () => {
  rows = [makeTask({
    title: "A readable task brief", description: "First line\nSecond line", priority: "high",
    source_url: "https://example.com/source", source_task_id: "source-1",
    created_at: "2026-01-01T12:00:00Z", updated_at: "2026-01-02T12:00:00Z",
    execution: { last_seen_turn_status: "completed", last_poll_at: "2026-01-03T12:00:00Z" },
    polling: { ...defaultPolling(), config: { ...defaultPolling().config, pr_id: "42" }, last_attempt_at: "2026-01-04T12:00:00Z" },
    requests: [{ id: "request-brief", status: "pending_approval", prompt: "Preserved frozen instruction", created_at: "2026-01-05T12:00:00Z" }],
  })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  expect(title.tagName).toBe("TEXTAREA");
  expect(detail.getByLabelText("Description").tagName).toBe("TEXTAREA");
  expect((detail.getByLabelText("Description") as HTMLTextAreaElement).value).toBe("First line\nSecond line");
  expect(detail.getByRole("heading", { name: rows[0].title })).toBeTruthy();
  for (const label of ["Waiting conditions · ANY", "Next check", "Last attempt", "Last success", "Created", "Updated", "Chat read", "Launch requests", "Frozen prompt"]) {
    expect(detail.queryByText(label)).toBeNull();
  }
  expect(detail.getByRole("link", { name: /Open source/ }).getAttribute("href")).toBe("https://example.com/source");
  expect(detail.getByRole("link", { name: "Created by source" }).getAttribute("href")).toBe("?task=source-1");
  fireEvent.click(detail.getByRole("tab", { name: "Polling" }));
  expect(ruleSource()).toBeTruthy();
  expect(detail.getByText("Last attempt")).toBeTruthy();
  expect(detail.queryByLabelText("Move to Done when PR is merged")).toBeNull();
  fireEvent.click(detail.getByRole("tab", { name: "History" }));
  expect(await detail.findByText("Frozen prompt")).toBeTruthy();
  expect(detail.getByText("Preserved frozen instruction")).toBeTruthy();
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("offers one card priority control and separate keyboard targets for ticket and Codex", async () => {
  rows = [makeTask({ ticket_url: "https://example.com/TASK-123", priority: "high" })];
  render(<App />);
  const select = await screen.findByLabelText("Priority for Review the next revision");
  const wrapper = select.closest<HTMLElement>(".card-with-link")!;
  const card = within(wrapper).getByRole("button", { name: /TASK Review the next revision/ });
  expect(within(wrapper).getAllByRole("combobox")).toHaveLength(2);
  const status = within(wrapper).getByRole("combobox", { name: "Status for Review the next revision" });
  const dot = status.querySelector(".column-dot");
  expect(dot?.getAttribute("aria-hidden")).toBe("true");
  fireEvent.click(dot!);
  expect(screen.getByRole("option", { name: "Polling" }).querySelector(".column-dot")).not.toBeNull();
  fireEvent.keyDown(status, { key: "Escape" });
  expect(wrapper.querySelector(".row-poll")?.textContent).toBe("");
  expect(card.querySelector("a, select, input, textarea, button")).toBeNull();
  expect(within(wrapper).queryByRole("img", { name: "High priority" })).toBeNull();
  for (const target of [select, within(wrapper).getByRole("link", { name: "TASK-123" }), within(wrapper).getByRole("button", { name: "Edit ticket" }), within(wrapper).getByRole("link", { name: /Open in Codex/ })]) {
    expect(target.closest(".task-card")).toBeNull();
    target.focus();
    expect(document.activeElement).toBe(target);
  }
  expect(screen.queryByLabelText("Title")).toBeNull();
  expect(calls.every(call => call.method === "GET")).toBe(true);
});
it("preserves title Enter submission and native validation without consuming IME composition", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "" } });
  fireEvent.keyDown(title, { key: "Enter" });
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(0);
  fireEvent.change(title, { target: { value: "A wrapped title saved with Enter" } });
  expect(fireEvent.keyDown(title, { key: "Enter", isComposing: true })).toBe(true);
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(0);
  fireEvent.keyDown(title, { key: "Enter" });
  await waitFor(() => expect(rows[0].title).toBe("A wrapped title saved with Enter"));
  expect(calls.filter(call => call.method === "PATCH")).toHaveLength(1);
});
it("keeps an existing multiline title unchanged when saving another Overview field", async () => {
  rows = [makeTask({ title: "Existing first line\nExisting second line" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  expect((await screen.findByLabelText("Title") as HTMLTextAreaElement).value).toBe(rows[0].title);
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "A changed brief\nWith a second line" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  await waitFor(() => expect(rows[0].description).toBe("A changed brief\nWith a second line"));
  expect(rows[0].title).toBe("Existing first line\nExisting second line");
});
it("approves a launch from the task row without opening details", async () => {
  rows = [
    makeTask({
      column: "inbox",
      requests: [
        {
          id: "request-1",
          status: "pending_approval",
          can_approve: true,
          prompt: "Review",
          created_at: "",
        },
      ],
    }),
  ];
  render(<App />);
  const approval = await screen.findByRole("button", { name: "Approve" });
  expect(approval.closest(".task-card")).toBeNull();
  fireEvent.click(approval);
  await screen.findByText("Starting Codex…");
  expect(screen.queryByRole("combobox", { name: "Move task" })).toBeNull();
  expect(calls.filter(call => call.method === "POST")).toEqual([
    { path: "/v1/tasks/task-1/approve-launch", method: "POST", body: { request_id: "request-1" } },
  ]);
});
it("opens details for multiple manual approvals and approves only the chosen request", async () => {
  rows = [makeTask({ column: "inbox", requests: [
    { id: "first", status: "pending_approval", can_approve: true, prompt: "First prompt", created_at: "" },
    { id: "second", status: "pending_approval", can_approve: true, prompt: "Second prompt", created_at: "", target_thread_id: "original-chat" },
    { id: "automatic", status: "pending_approval", prompt: "Automatic prompt", created_at: "" },
  ] })];
  render(<App />);
  expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
  fireEvent.click(await screen.findByRole("button", { name: "2 approvals" }));
  const target = await screen.findByRole("link", { name: "Open target chat ↗" });
  const request = within(target.closest(".request") as HTMLElement);
  fireEvent.click(request.getByText("Frozen prompt"));
  expect(request.getByText("Second prompt")).toBeTruthy();
  fireEvent.click(request.getByRole("button", { name: "Approve" }));
  await waitFor(() => expect(calls.find(call => call.method === "POST")?.body).toEqual({ request_id: "second" }));
  await waitFor(() => expect(screen.getAllByRole("button", { name: "Approve" })).toHaveLength(2));
});
it("keeps the existing inspector open when the row approval is clicked", async () => {
  rows = [makeTask({ title: "Keep reading" }), makeTask({ id: "other", column: "inbox", requests: [
    { id: "another-request", status: "pending_approval", can_approve: true, prompt: "Review", created_at: "" },
  ] })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const approval = await screen.findByRole("button", { name: "Approve" });
  const title = await screen.findByRole("textbox", { name: "Title" }) as HTMLTextAreaElement;
  expect(title.value).toBe("Keep reading");
  fireEvent(approval, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
  fireEvent.click(approval);
  await screen.findByText("Starting Codex…");
  expect(screen.getByRole("textbox", { name: "Title" })).toBe(title);
});
beforeEach(() => {
  historyEvents = [];
  rows = [makeTask()];
  calls = [];
  window.history.replaceState(null, "", "/");
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
      onopen = null;
      onerror = null;
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      const method = options?.method || "GET";
      calls.push({
        path,
        method,
        body: options?.body ? JSON.parse(options.body as string) : undefined,
      });
      const body = options?.body
        ? JSON.parse(options.body as string)
        : undefined;
      let payload: unknown =
        path === "/v1/task-cards" ? rows.filter(task=>task.column!=="done").map(task => compactTask(task)) : path.endsWith("/events") ? historyEvents.filter(event => path === `/v1/tasks/${event.task_id}/events`) : rows.find((t) => path === `/v1/tasks/${t.id}`) || {};
      if (method === "PATCH") {
        const task = rows.find((t) => path === `/v1/tasks/${t.id}`)!;
        payload = { ...task, ...body, version: task.version + 1 };
        rows = rows.map((t) => t.id === task.id ? payload as Task : t);
      }
      if (method === "PUT" && path.endsWith("/polling")) {
        const id = path.split("/")[3];
        const task = rows.find((t) => t.id === id)!;
        payload = { ...task, polling: body.polling, version: task.version + 1 };
        rows = rows.map((t) => (t.id === id ? (payload as Task) : t));
      }
      if (method === "POST" && path.endsWith("/pr-link")) {
        const task = rows.find(t => path === `/v1/tasks/${t.id}/pr-link`)!;
        if (body.expected_version !== task.version) return { ok: false, status: 409, json: async () => ({error: "This card changed"}) };
        const saved = { ...task, linked_pr_id: body.pr ? body.pr.split("/").at(-1) : "", version: task.version + 1 };
        rows = rows.map(t => t.id === task.id ? saved : t);
        payload = compactTask(saved);
      }
      if (method === "POST" && path.endsWith("/approve-launch")) {
        rows = rows.map(task => path === `/v1/tasks/${task.id}/approve-launch` ? {
          ...task, requests: task.requests.map(r => r.id === body.request_id ? { ...r, status: "starting", can_approve: false } : r),
        } : task);
      }
      if (method === "POST" && path.endsWith("/ticket")) {
        const task = rows.find(t => path === `/v1/tasks/${t.id}/ticket`)!;
        const prChanged = (task.ticket_url || "") !== body.ticket_url;
        const saved = { ...task, ticket_url: body.ticket_url, linked_pr_id: prChanged ? "" : task.linked_pr_id,
          pr_status: prChanged ? undefined : task.pr_status, version: task.version + 1 };
        rows = rows.map(t => t.id === task.id ? saved : t);
        payload = compactTask(saved);
      }
      if (method === "POST" && path.endsWith("/priority")) {
        const task = rows.find(t => path === `/v1/tasks/${t.id}/priority`)!;
        const saved = { ...task, priority: body.priority, version: task.version + 1 };
        rows = rows.map(t => t.id === task.id ? saved : t);
        payload = compactTask(saved);
      }
      if (method === "POST" && path.endsWith("/chat")) {
        const task = rows.find(t => path === `/v1/tasks/${t.id}/chat`)!;
        payload = { ...task, thread_id: body.thread_id, version: task.version + 1 };
        rows = rows.map(t => t.id === task.id ? payload as Task : t);
      }
      if (method === "POST" && path === "/v1/tasks") {
        payload = makeTask({ id: "new-source", ...body });
        rows = [...rows, payload as Task];
      }
      if (method === "POST" && (path.endsWith("/move") || path.endsWith("/reorder"))) {
        const id = path.split("/")[3];
        const task = rows.find((t) => t.id === id)!;
        payload = { ...task, column: body.column, version: task.version + 1 };
        rows = rows.map((t) => (t.id === id ? (payload as Task) : t));
      }
      return { ok: true, status: 200, json: async () => payload };
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
describe("board operator flows", () => {
  it("deep links to a task without moving it or starting work", async () => {
    window.history.replaceState(null, "", "/?task=task-1");
    render(<App />);
    await screen.findByRole("combobox", { name: "Move task" });
    expect(calls.every((c) => c.method === "GET")).toBe(true);
    expect(screen.queryByRole("button", { name: "Start" })).toBeNull();
    expect(screen.queryByText("Completed")).toBeNull();
  });
  it("opens the polling form instead of moving an unconfigured task", async () => {
    render(<App />);
    const card = await screen.findByRole("button", {
      name: /TASK Review the next revision/,
    });
    fireEvent.click(card);
    await screen.findByRole("combobox", { name: "Move task" });
    chooseOption(screen.getByRole("combobox", { name: "Move task" }), "polling");
    await screen.findByText(
      "Add a polling configuration before moving to Polling.",
    );
    expect(
      screen
        .getByRole("tab", { name: "Polling" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    expect(calls.some((c) => c.method !== "GET")).toBe(false);
    expect(
      screen.getByRole("button", { name: "Activate waiting" }),
    ).toBeTruthy();
  });
  it("routes an invalid Polling drop into configuration without a write", async () => {
    render(<App />);
    await screen.findByRole("button", {
      name: /TASK Review the next revision/,
    });
    const dataTransfer = { setData() {}, getData: () => rows[0].id };
    fireEvent.dragStart(document.querySelector('[data-task-id]')!, { dataTransfer });
    fireEvent.drop(screen.getByText("Polling", {selector: "[data-drop-status]"}), { dataTransfer });
    await screen.findByRole("tab", { name: "Polling", selected: true });
    expect(calls.some((c) => c.method !== "GET")).toBe(false);
  });
  it("starts with Sources collapsed and keeps paused sources accessible", async () => {
    rows = [
      makeTask({
        id: "source",
        title: "Assigned reviews",
        column: "todo",
        polling: {
          type: "pr_review_source",
          mode: "repeat",
          config: { login: "me", interval_seconds: 60 },
          action: {
            type: "create_task",
            child_definition: {
              title: "Review PR",
              description: "",
              config: { ...emptyConfig(), initial_prompt: "Review the PR" },
            },
          },
        },
      }),
    ];
    render(<App />);
    const source = await screen.findByRole("button", { name: /Paused · TODO/ });
    expect(screen.queryByText("Paused · TODO")).toBeNull();
    expect(source.querySelector('.origin-icon')).not.toBeNull();
    expect(source.querySelector('.source-dot')).not.toBeNull();
    expect(source.getAttribute('title')).toContain('Paused · TODO');
    fireEvent.click(source);
    await screen.findByRole('button', { description: 'Source settings' });
    fireEvent.click(screen.getByRole("button", { name: "Expand sources" }));
    expect(screen.getByText("Paused · TODO")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Collapse sources" }));
    expect(screen.queryByText("Paused · TODO")).toBeNull();
  });
  it("shows the source's child definition and opens its history without losing the draft", async () => {
    rows = [sourceTask()];
    historyEvents = [{ id: "source-edit", task_id: "source", kind: "polling_configured", event_key: "", result_task_id: "",
      created_at: "2026-01-15T10:00:00Z", payload: { changes: [
        { path: ["polling", "action", "child_definition", "initial_prompt"], before: "Previous child prompt\nSecond line", after: "Current child prompt" },
      ] } }];
    window.history.replaceState(null, "", "/?task=source");
    render(<App />);
    await screen.findByRole("button", { description: "Task template" });
    expect(
      screen.getByRole("heading", { name: "Source" }),
    ).toBeTruthy();
    expect((initialPrompt() as HTMLTextAreaElement).value).toBe(
      "Use $scan-internal-radar",
    );
    fireEvent.click(screen.getByRole("button", { name: "Execution settings" }));
    expect(
      (screen.getByLabelText("Working directory") as HTMLInputElement).value,
    ).toBe("/workspace/journalist");
    fireEvent.change(initialPrompt(), { target: { value: "Unsaved child prompt" } });
    fireEvent.click(screen.getByRole("tab", { name: "History" }));
    expect((await screen.findByText("Previous child prompt Second line")).textContent).toBe("Previous child prompt\nSecond line");
    expect(screen.getByText("Current child prompt")).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect((initialPrompt() as HTMLTextAreaElement).value).toBe("Unsaved child prompt");
    expect(screen.queryByRole("button", { name: /Templates/ })).toBeNull();
    expect(calls.some((c) => c.path.includes("template"))).toBe(false);
    expect(screen.queryByDisplayValue("unused source prompt")).toBeNull();
    expect(screen.queryByDisplayValue("/workspace/remote_debugger")).toBeNull();
  });
  it("creates a source directly with its child definition", async () => {
    render(<App />);
    await screen.findByRole("button", {
      name: /TASK Review the next revision/,
    });
    fireEvent.click(screen.getByRole("button", { name: /Add source/ }));
    fireEvent.change(screen.getByLabelText("Source name"), {
      target: { value: "My reviews" },
    });
    expect(screen.queryByLabelText("Your Arcanum login")).toBeNull();
    fireEvent.change(screen.getByLabelText("Task title"), {
      target: { value: "Review {{pr_id}}" },
    });
    fireEvent.change(initialPrompt(), {
      target: { value: "Check {{pr_url}}" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Execution settings" }));
    fireEvent.change(screen.getByLabelText("Working directory"), {
      target: { value: "/workspace/review" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create source" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "POST")).toBe(true),
    );
    expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
      title: "My reviews",
      column: "todo",
      polling: {
        action: {
          type: "create_task",
          child_definition: {
            title: "Review {{pr_id}}",
            config: {
              initial_prompt: "Check {{pr_url}}",
              execution: { cwd: "/workspace/review" },
            },
          },
        },
      },
    });
    expect(JSON.stringify(calls)).not.toContain("template");
  });
  it("saves trigger and child settings together without changing existing children", async () => {
    rows = [
      sourceTask(),
      makeTask({ id: "child", source_task_id: "source", column: "inbox" }),
    ];
    window.history.replaceState(null, "", "/?task=source");
    render(<App />);
    await findInitialPrompt();
    fireEvent.change(initialPrompt(), {
      target: { value: "Future instruction" },
    });
    sourcePanel("Source settings");
    expect(screen.getByText(/PR status: 30 seconds/)).toBeTruthy();
    expect(screen.queryByLabelText("Check every · seconds")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save source" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "PUT")).toBe(true),
    );
    const writes = calls.filter((c) => c.method !== "GET");
    expect(writes).toHaveLength(1);
    expect(writes[0]).toMatchObject({
      path: "/v1/tasks/source/polling",
      body: {
        expected_version: 3,
        polling: {
          config: { interval_seconds: 60 },
          action: {
            child_definition: {
              config: { initial_prompt: "Future instruction" },
            },
          },
        },
      },
    });
    expect(rows.find((t) => t.id === "child")?.config.initial_prompt).toBe("");
  });
  it("links a generated task back to its source without template metadata", async () => {
    rows = [makeTask({ source_task_id: "source" })];
    window.history.replaceState(null, "", "/?task=task-1");
    render(<App />);
    expect(
      (
        await screen.findByRole("link", { name: "Created by source" })
      ).getAttribute("href"),
    ).toBe("?task=source");
    expect(screen.queryByText(/Template snapshot/)).toBeNull();
  });
});
function sourceTask(): Task {
  return makeTask({
    id: "source",
    title: "Monday radar",
    column: "polling",
    version: 3,
    thread_id: "",
    config: {
      ...emptyConfig(),
      initial_prompt: "unused source prompt",
      execution: {
        ...emptyConfig().execution,
        cwd: "/workspace/remote_debugger",
      },
    },
    polling: {
      type: "pr_review_source",
      mode: "repeat",
      config: { login: "reviewer", interval_seconds: 60 },
      action: {
        type: "create_task",
        child_definition: {
          title: "Review {{pr_id}}",
          description: "",
          config: {
            ...emptyConfig(),
            initial_prompt: "Use $scan-internal-radar",
            execution: {
              ...emptyConfig().execution,
              cwd: "/workspace/journalist",
            },
          },
        },
      },
    },
  });
}
it("retains a source draft while adopting a version with unchanged owned settings", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const original = sourceTask();
  const save = vi.fn(
    async (polling: Polling, _enabled: boolean, version: number) => makeTask({ polling, version: version + 1 }),
  );
  const view = render(
    <SourceEditor task={original} busy={false} onSave={save} />,
  );
  fireEvent.change(initialPrompt(), {
    target: { value: "My draft" },
  });
  view.rerender(
    <SourceEditor
      task={{ ...original, version: 4 }}
      busy={false}
      onSave={save}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0][2]).toBe(4);
  expect(save.mock.calls[0][0]).toMatchObject({
    action: { child_definition: { config: { initial_prompt: "My draft" } } },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1][2]).toBe(5);
});

it("pauses a source independently while preserving its unsaved child draft", async () => {
  rows = [sourceTask()];
  window.history.replaceState(null, "", "/?task=source");
  render(<App />);
  await findInitialPrompt();
  fireEvent.change(initialPrompt(), {
    target: { value: "Unsaved future prompt" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Pause source" }));
  await screen.findByRole("button", { name: "Enable source" });
  expect(calls.filter((c) => c.method !== "GET")).toEqual([
    {
      path: "/v1/tasks/source/move",
      method: "POST",
      body: { expected_version: 3, column: "todo", keep_position: true },
    },
  ]);
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe(
    "Unsaved future prompt",
  );
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(calls.some((c) => c.method === "PUT")).toBe(true));
  expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({
    expected_version: 4,
  });
  expect(rows[0].column).toBe("todo");
});
it("copies optional waiting defaults inactive with one continuation instruction", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const save = vi.fn(async (polling: Polling, _enabled: boolean, version: number) => makeTask({ polling, version: version + 1 }));
  render(<SourceEditor task={sourceTask()} busy={false} onSave={save} />);
  fireEvent.click(screen.getByLabelText("Copy waiting rules"));
  fireEvent.change(rulePrompt(), {
    target: { value: "Review the new revision" },
  });
  const promptPanel = screen.getByRole('region', { name: 'Prompt action' });
  expect(within(promptPanel).getByText('Execution settings')).toBeTruthy();
  expect(screen.queryByText(/Permissions/)).toBeNull();
  expect(screen.queryByLabelText('Approval policy')).toBeNull();
  fireEvent.click(within(promptPanel).getByRole('button', { name: 'Execution settings' }));
  fireEvent.change(within(promptPanel).getByLabelText('Model'), { target: { value: 'child-model' } });
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0][0]).toMatchObject({
    action: {
      child_definition: {
        config: { execution: { model: 'child-model', approval_policy: 'on-request', approvals_reviewer: 'auto_review', sandbox_mode: 'workspace-write' } },
        polling: { type: "rules", mode: "once", config: { rules: [expect.objectContaining({ type: "pr_wait", action: expect.objectContaining({ type: "resume_task", prompt: "Review the new revision" }), config: expect.objectContaining({ pr_id: "{{pr_id}}" }) }), expect.anything()] } },
      },
    },
  });
});

it("preserves a PR waiting draft when switching to cron and requires explicit PR values", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const t = sourceTask();
  t.polling!.action.child_definition!.config.continuation_prompt =
    "Keep this follow-up";
  t.polling!.action.child_definition!.polling = {
    ...defaultPolling(),
    config: {
      login: "reviewer",
      pr_id: "{{pr_id}}",
      author: "{{author}}",
      conditions: ["new_commit"],
      interval_seconds: 60,
    },
  };
  const save = vi.fn(async (polling: Polling, _enabled: boolean, version: number) => makeTask({ polling, version: version + 1 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  chooseSource("Cron schedule");
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  expect(await screen.findByText(/explicit positive PR ID/)).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  expect((ruleSource() as HTMLInputElement).value).toBe(
    "{{pr_id}}",
  );

  fireEvent.change(ruleSource(), {
    target: { value: "123" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  expect(await screen.findByText(/for the author/)).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText("PR author"), {
    target: { value: "" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0][0]).toMatchObject({
    type: "cron",
    action: {
      child_definition: { config: { continuation_prompt: "Keep this follow-up" }, polling: { config: { rules: [expect.objectContaining({ config: expect.objectContaining({ pr_id: "123", author: "" }) })] } } },
    },
  });
});
it("starts a new cron waiting definition with blank PR ID and author", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const save = vi.fn(async (polling: Polling) => makeTask({ polling, version: 1 }));
  render(<SourceEditor busy={false} onSave={save} />);
  chooseSource("Cron schedule");
  fireEvent.click(screen.getByLabelText("Copy waiting rules"));
  expect((ruleSource() as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("PR author") as HTMLInputElement).value).toBe(
    "",
  );
});

it("edits initial launch policy independently of execution approvals", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const save = vi.fn(async (polling: Polling, _enabled: boolean, version: number) => makeTask({ polling, version: version + 1 }));
  render(<SourceEditor task={sourceTask()} busy={false} onSave={save} />);
  sourcePanel('Initial prompt action');
  expect(screen.getByRole('combobox', { name: 'Initial launch' }).textContent).toContain('Аппрув + промпт');
  fireEvent.click(screen.getByRole('combobox', { name: 'Initial launch' }));
  fireEvent.click(screen.getByRole('option', { name: 'Automatic · trusted PR authors' }));
  fireEvent.change(screen.getByLabelText("Trusted PR authors"), {
    target: { value: "alice, bob" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save source" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0][0]).toMatchObject({
    action: {
      initial_launch: { mode: "trusted_authors", authors: ["alice", "bob"] },
    },
  });
  expect(screen.getByText(/Each child’s rules choose/)).toBeTruthy();
});

it("loads full details only on selection and retries failed details without blank editors", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  let failed = true;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/v1/tasks/task-1" && failed) return { ok: false, status: 503, json: async () => ({ error: "Details unavailable" }) } as Response;
    return original(path, options);
  });
  render(<App />);
  const card = await screen.findByRole("button", { name: /TASK Review the next revision/ });
  expect(calls.every(c=>["/v1/task-cards", "/v1/personal-prs"].includes(c.path.split("?")[0]))).toBe(true);
  fireEvent.click(card);
  await screen.findByText("Details unavailable");
  expect(screen.queryByRole("button", { name: "Save this task" })).toBeNull();
  failed = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry details" }));
  await screen.findByRole("combobox", { name: "Move task" });
});
it("ignores a delayed response after selecting another compact card", async () => {
  rows.push(makeTask({ id: "task-2", title: "Other task" }));
  const original = vi.mocked(fetch).getMockImplementation()!;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>((done) => { resolve = done; });
  vi.mocked(fetch).mockImplementation((path, options) => path === "/v1/tasks/task-1" ? held : original(path, options));
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: /TASK Review the next revision/ }));
  await screen.findByText("Loading details…");
  fireEvent.click(screen.getByRole("button", { name: /TASK Other task/ }));
  await screen.findByDisplayValue("Other task");
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
  await waitFor(() => expect((screen.getByLabelText("Title") as HTMLTextAreaElement).value).toBe("Other task"));
  expect(screen.queryByDisplayValue("Review the next revision")).toBeNull();
});
it("preserves an unsaved source prompt when background details refresh fails and retries", async () => {
  rows = [sourceTask()];
  window.history.replaceState(null, "", "/?task=source");
  render(<App />);
  const prompt = await findInitialPrompt();
  fireEvent.change(prompt, { target: { value: "Unsaved draft" } });
  const original = vi.mocked(fetch).getMockImplementation()!;
  let failed = true;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/v1/tasks/source" && failed) return { ok: false, status: 503, json: async () => ({ error: "Details refresh unavailable" }) } as Response;
    return original(path, options);
  });
  fireEvent.focus(window);
  await screen.findByText("Details refresh unavailable");
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe("Unsaved draft");
  expect(initialPrompt()).toBe(prompt);
  failed = false;
  fireEvent.click(screen.getByRole("button", { name: "Retry details" }));
  await waitFor(() => expect(screen.queryByText("Details refresh unavailable")).toBeNull());
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe("Unsaved draft");
  expect(initialPrompt()).toBe(prompt);
});
it("does not promote stale full settings to the compact reorder version", async () => {
  rows = [makeTask({ config: { ...emptyConfig(), initial_prompt: "Old settings" } }), makeTask({ id: "task-2" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  await screen.findByRole("combobox", { name: "Move task" });
  rows = [makeTask({ version: 2, config: { ...emptyConfig(), initial_prompt: "External settings" } }), makeTask({ id: "task-2" })];
  const original = vi.mocked(fetch).getMockImplementation()!;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>((done) => { resolve = done; });
  let detailReads = 0;
  vi.mocked(fetch).mockImplementation((path, options) => {
    if (path === "/v1/tasks/task-1" && (!options?.method || options.method === "GET")) {
      detailReads++;
      if (detailReads <= 2) return held;
    }
    if (String(path).endsWith("/reorder")) return original(path, options).then(async (response) => ({ ...response, json: async () => compactTask(await response.json()) }) as Response);
    return original(path, options);
  });
  fireEvent.focus(window);
  await waitFor(() => expect(detailReads).toBe(2));
  const card = document.querySelector('[data-task-id="task-1"]')!;
  const dataTransfer = { setData() {}, getData: () => "task-1", effectAllowed: "", dropEffect: "" };
  fireEvent.dragStart(card, { dataTransfer });
  fireEvent.dragOver(screen.getByRole("region", { name: "Active tasks" }), { dataTransfer, clientY: 100 });
  fireEvent.drop(screen.getByRole("region", { name: "Active tasks" }), { dataTransfer, clientY: 100 });
  await waitFor(() => expect(rows[0].version).toBe(3));
  await waitFor(() => expect(detailReads).toBeGreaterThan(2));
  resolve({ ok: true, status: 200, json: async () => makeTask({ version: 2, config: { ...emptyConfig(), initial_prompt: "Delayed obsolete settings" } }) } as Response);
  fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  await waitFor(() => expect((screen.getByLabelText("Initial prompt") as HTMLTextAreaElement).value).toBe("External settings"));
});

it("shows full field changes immediately in the history of a Done card", async () => {
  rows = [makeTask({ column: "done", description: "" })];
  const event = (id: string, kind: string, payload: unknown): TaskEvent => ({
    id, task_id: "task-1", event_key: "", result_task_id: "", kind, payload, created_at: `2026-01-15T10:0${id}:00Z`,
  });
  historyEvents = [event("1", "priority_changed", { priority: "high" }), event("2", "edited", { changes: [
    { path: ["description"], before: "An earlier description\nWith another line", after: "" },
    { path: ["title"], before: "Earlier name", after: "New name" },
    { path: ["initial_prompt"], before: "Previous prompt\nCheck the log", after: "Updated prompt\nCheck the snapshot" },
    { path: ["polling", "config", "conditions"], before: ["Earlier condition"], after: ["New condition"] },
  ] })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const tab = await screen.findByRole("tab", { name: "History" });
  expect(calls.some(call => call.path.endsWith("/events"))).toBe(false);
  fireEvent.click(tab);
  const timeline = await screen.findByRole("list", { name: "Task history" });
  const [edit, legacy] = within(timeline).getAllByRole("listitem").filter(item => item.parentElement === timeline);
  expect(within(edit).getByText("Earlier name").closest("del")).toBeTruthy();
  expect(within(edit).getByText("New name").closest("ins")).toBeTruthy();
  expect(within(edit).getByText("Empty")).toBeTruthy();
  expect(within(legacy).getByText("Unknown")).toBeTruthy();
  expect(within(legacy).getByText("High")).toBeTruthy();
  expect(within(edit).getByText("An earlier description With another line").textContent).toBe("An earlier description\nWith another line");
  expect(within(edit).getByText("Previous prompt Check the log").textContent).toBe("Previous prompt\nCheck the log");
  expect(within(edit).getByText("Updated prompt Check the snapshot").textContent).toBe("Updated prompt\nCheck the snapshot");
  expect(within(edit).getByText("Earlier condition")).toBeTruthy();
  expect(within(edit).getByText("New condition")).toBeTruthy();
  expect(within(timeline).queryByRole("button")).toBeNull();
});

it("edits overview text preserving execution/source and exposes History", async () => {
  const config = { ...emptyConfig(), initial_prompt: "Keep prompt" };
  rows = [makeTask({ source_url: "https://example.com/pr", config, polling: { ...defaultPolling(), config: { ...defaultPolling().config, pr_id: "42", login: "reviewer" } } })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "New title" } });
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "First line\nSecond line" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  await waitFor(() => expect(rows[0].title).toBe("New title"));
  expect(rows[0].description).toBe("First line\nSecond line");
  expect(rows[0].config).toEqual(config);
  expect(rows[0].source_url).toBe("https://example.com/pr");
  expect(screen.queryByRole("tab", { name: "Settings" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "Activity" })).toBeNull();
  fireEvent.click(screen.getByRole("tab", { name: "History" }));
  await waitFor(() => expect(calls.some(c => c.path.endsWith("/events"))).toBe(true));
  fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  expect(screen.getByLabelText("Source URL")).toBeTruthy();
  expect(screen.getByLabelText("Initial prompt")).toBeTruthy();
  expect(screen.queryByLabelText("Title")).toBeNull();
  fireEvent.change(ruleSource(), { target: { value: "123" } });
  fireEvent.change(screen.getByLabelText("Initial prompt"), { target: { value: "Changed prompt" } });
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest settings" })).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(rows[0].config.initial_prompt).toBe("Changed prompt"));
  expect(rows[0].title).toBe("New title");
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest settings" })).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(rows[0].polling?.config.rules?.[0].config.pr_id).toBe("123"));
  fireEvent.change(screen.getByLabelText("Initial prompt"), { target: { value: "Another draft" } });
  fireEvent.change(ruleSource(), { target: { value: "456" } });
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest settings" })).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(rows[0].polling?.config.rules?.[0].config.pr_id).toBe("456"));
  expect((screen.getByLabelText("Initial prompt") as HTMLTextAreaElement).value).toBe("Another draft");
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest settings" })).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(rows[0].config.initial_prompt).toBe("Another draft"));
});
it("preserves overview drafts and blocks replacement of externally edited fields", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Local draft" } });
  rows = [makeTask({ version: 2, source_url: "https://example.com/new-source", updated_at: "2026-01-02T12:00:00Z", config: { ...emptyConfig(), initial_prompt: "External prompt" } })];
  fireEvent.focus(window);
  await waitFor(() => expect(calls.filter(c => c.path === "/v1/tasks/task-1").length).toBeGreaterThan(1));
  await waitFor(() => expect(screen.queryByText("Loading details…")).toBeNull());
  await screen.findByRole("link", { name: /Open source/ });
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Local draft");
  fireEvent.blur(screen.getByLabelText("Title"));
  await waitFor(() => expect(rows[0].title).toBe("Local draft"));
  expect(rows[0].config.initial_prompt).toBe("External prompt");
  await waitFor(() => expect(screen.queryByText("Saving overview…")).toBeNull());
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "My description" } });
  rows = [{ ...rows[0], version: 4, description: "External description" }];
  fireEvent.focus(window);
  await screen.findByRole("button", { name: "Reload latest overview" });
  expect((screen.getByLabelText("Description") as HTMLTextAreaElement).value).toBe("My description");
  const writes = calls.filter(c => c.method === "PATCH").length;
  fireEvent.blur(screen.getByLabelText("Title"));
  expect(calls.filter(c => c.method === "PATCH").length).toBe(writes);
  fireEvent.click(screen.getByRole("button", { name: "Reload latest overview" }));
  expect((screen.getByLabelText("Description") as HTMLTextAreaElement).value).toBe("External description");
});
it("does not bless a concurrent overview save reply and preserves typing during a save", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>(done => { resolve = done; });
  vi.mocked(fetch).mockImplementation((path, options) => options?.method === "PATCH" ? held : original(path, options));
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Submitted title" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Typing while saving" } });
  rows = [makeTask({ title: "Concurrent title", version: 3 })];
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
  await screen.findByRole("button", { name: "Reload latest overview" });
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Typing while saving");
  await waitFor(() => expect(screen.queryByText("Saving overview…")).toBeNull());
  fireEvent.blur(screen.getByLabelText("Title"));
  expect(rows[0].title).toBe("Concurrent title");
});

it("does not bless a concurrent unified workflow save reply", async () => {
  const initial = { ...defaultPolling(), config: { ...defaultPolling().config, pr_id: "42" } };
  const t = makeTask({ polling: initial });
  const concurrent = { ...t, version: 3, polling: { ...initial, config: { ...initial.config, pr_id: "44" } } };
  const save = vi.fn(async () => concurrent);
  const { rerender } = render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.change(ruleSource(), { target: { value: "43" } });
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  rerender(<WorkflowForm task={concurrent} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  await screen.findByRole("button", { name: "Reload latest settings" });
  fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
  expect(save).toHaveBeenCalledTimes(1);
  expect((ruleSource() as HTMLInputElement).value).toBe("43");
});
it("saves the title with Cmd+Enter and links an existing chat from its card", async () => {
  rows = [makeTask({ thread_id: "", priority: "normal" })];
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "Keyboard saved" } });
  fireEvent.keyDown(title, { key: "Enter", metaKey: true, isComposing: true });
  fireEvent.keyDown(title, { key: "Enter", metaKey: true, repeat: true });
  expect(calls.filter(c => c.method === "PATCH")).toHaveLength(0);
  fireEvent.keyDown(title, { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].title).toBe("Keyboard saved"));
  expect(screen.getByLabelText("Priority for Keyboard saved").textContent).toContain("Normal");
  await waitFor(() => expect((screen.getByRole("button", { name: "Link Codex: no chat linked" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "Link Codex: no chat linked" }));
  const chat = screen.getByLabelText("Chat ID or link");
  fireEvent.change(chat, { target: { value: "codex://threads/existing-chat" } });
  fireEvent.click(screen.getByRole("button", { name: rows[0].thread_id ? "Save chat" : "Link chat" }));
  await waitFor(() => expect(rows[0].thread_id).toBe("existing-chat"));
  expect(calls.find(c => c.path.endsWith("/chat") && c.method === "POST")?.body).toEqual({ expected_version: 2, thread_id: "existing-chat" });
  const links = screen.getAllByRole("link", { name: /Open in Codex/ });
  expect(links).toHaveLength(1);
  expect(links.every(link => link.getAttribute("href") === "codex://threads/existing-chat")).toBe(true);
  const boardLink = links.find(link => link.closest(".card-slot"))!;
  expect(boardLink.closest("button")).toBeNull();
  const count = calls.filter(c => c.method !== "GET").length;
  boardLink.addEventListener("click", e => e.preventDefault());
  fireEvent.click(boardLink);
  expect(calls.filter(c => c.method !== "GET")).toHaveLength(count);
});
it("Cmd+Enter saves the focused polling section and respects native validation", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  const title = await screen.findByLabelText("Title");
  fireEvent.change(title, { target: { value: "" } });
  fireEvent.keyDown(title, { key: "Enter", metaKey: true });
  expect(calls.filter(c => c.method === "PATCH")).toHaveLength(0);
  fireEvent.click(screen.getByRole("tab", { name: "Polling" }));
  const prompt = screen.getByLabelText("Initial prompt");
  fireEvent.change(prompt, { target: { value: "Keyboard prompt" } });
  fireEvent.keyDown(prompt, { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].config.initial_prompt).toBe("Keyboard prompt"));
  expect(calls.filter(c => c.method === "PUT")).toHaveLength(0);
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "Configure waiting" }));
  fireEvent.change(ruleSource(), { target: { value: "43" } });
  expect(screen.queryByLabelText("Your Arcanum login")).toBeNull();
  fireEvent.keyDown(ruleSource(), { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].polling?.config.rules?.[0].config.pr_id).toBe("43"));
  expect(rows[0].polling?.type).toBe("rules");
  await waitFor(() => expect((screen.getByRole("button", { name: "Save settings" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.keyDown(ruleSource(), { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].polling?.config.rules?.[0].config.pr_id).toBe("43"));
});
it("preserves new overview typing during an ordinary save and saves sources with Cmd+Enter", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>(done => { resolve = done; });
  vi.mocked(fetch).mockImplementation((path, options) => options?.method === "PATCH" ? held : original(path, options));
  const view = render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Submitted title" } });
  fireEvent.blur(screen.getByLabelText("Title"));
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "New draft" } });
  rows = [makeTask({ title: "Submitted title", version: 2 })];
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
  await screen.findByText("Overview saved.");
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("New draft");
  expect(screen.queryByRole("button", { name: "Reload latest overview" })).toBeNull();
  view.unmount();
  rows = [sourceTask()];
  vi.mocked(fetch).mockImplementation(original);
  window.history.replaceState(null, "", "/?task=source");
  render(<App />);
  const prompt = await findInitialPrompt();
  fireEvent.change(prompt, { target: { value: "Keyboard source prompt" } });
  fireEvent.keyDown(prompt, { key: "Enter", metaKey: true });
  await waitFor(() => expect(rows[0].polling?.action.child_definition?.config.initial_prompt).toBe("Keyboard source prompt"));
});
it("edits card priority without details or ordering and attaches a chat in its dialog", async () => {
  rows = [makeTask({ thread_id: "" })];
  render(<App />);
  const priority = await screen.findByLabelText("Priority for Review the next revision");
  chooseOption(priority, "high");
  await waitFor(() => expect(rows[0].priority).toBe("high"));
  expect(calls.find(c => c.path.endsWith("/priority") && c.method === "POST")?.body).toEqual({ expected_version: 1, priority: "high" });
  expect(calls.some(c => c.path === "/v1/tasks/task-1")).toBe(false);
  expect(rows[0].position).toBe(1);
  expect(screen.queryByLabelText("Title")).toBeNull();
  const codex = screen.getByRole("button", { name: "Link Codex: no chat linked" });
  expect(codex.closest(".task-card")).toBeNull();
  await waitFor(() => expect((codex as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(codex);
  const cancelledChat = screen.getByLabelText("Chat ID or link");
  fireEvent.change(cancelledChat, { target: { value: "Discard this draft" } });
  const beforeCancel = calls.filter(call => call.method !== "GET").length;
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByLabelText("Chat ID or link")).toBeNull();
  expect(calls.filter(call => call.method !== "GET")).toHaveLength(beforeCancel);
  fireEvent.click(codex);
  const chat = screen.getByLabelText("Chat ID or link");
  expect((chat as HTMLInputElement).value).toBe("");
  fireEvent.change(chat, { target: { value: "codex://threads/inline-chat" } });
  fireEvent.click(screen.getByRole("button", { name: "Link chat" }));
  await waitFor(() => expect(rows[0].thread_id).toBe("inline-chat"));
  expect(screen.getByRole("link", { name: /Open in Codex/ }).getAttribute("href")).toBe("codex://threads/inline-chat");
  expect(screen.queryByLabelText("Title")).toBeNull();
});
it("keeps an Overview text draft after a safe compact card priority change", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Unsaved text" } });
  chooseOption(screen.getByLabelText("Priority for Review the next revision"), "low");
  await waitFor(() => expect(rows[0].priority).toBe("low"));
  await waitFor(() => expect(screen.queryByText("Saving overview…")).toBeNull());
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest overview" })).toBeNull());
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Unsaved text");
  fireEvent.blur(screen.getByLabelText("Title"));
  await waitFor(() => expect(rows[0].title).toBe("Unsaved text"));
  expect(rows[0].priority).toBe("low");
});
it("retains drafts on inline priority conflict and does not certify unseen settings from a newer compact reply", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let rejectPriority = true;
  let holdDetails = false;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>(done => { resolve = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (options?.method === "POST" && String(path).endsWith("/priority")) {
      if (rejectPriority) return { ok: false, status: 409, json: async () => ({ error: "Priority changed elsewhere" }) } as Response;
      rows = [makeTask({ priority: "high", version: 3, config: { ...emptyConfig(), initial_prompt: "Unseen newer prompt" } })];
      holdDetails = true;
      return { ok: true, status: 200, json: async () => compactTask(rows[0]) } as Response;
    }
    if (holdDetails && path === "/v1/tasks/task-1" && options?.method === "PATCH") {
      calls.push({ path, method: "PATCH", body: JSON.parse(options.body as string) });
      return { ok: false, status: 409, json: async () => ({ error: "Stale detail version" }) } as Response;
    }
    if (holdDetails && path === "/v1/tasks/task-1" && (!options?.method || options.method === "GET")) return held;
    return original(path, options);
  });
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Keep draft" } });
  chooseOption(screen.getByLabelText("Priority for Review the next revision"), "high");
  await screen.findByText("Priority changed elsewhere");
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Keep draft");
  await waitFor(() => expect(screen.queryByText("Saving overview…")).toBeNull());
  rejectPriority = false;
  chooseOption(screen.getByLabelText("Priority for Review the next revision"), "high");
  await waitFor(() => expect(screen.queryByText("Saving overview…")).toBeNull());
  fireEvent.blur(screen.getByLabelText("Title"));
  await waitFor(() => expect(calls.some(call => call.method === "PATCH")).toBe(true));
  expect(calls.find(call => call.method === "PATCH")?.body).toMatchObject({ expected_version: 1 });
  // The compact reply must not grant stale full settings its newer version.
  rows = [makeTask({ priority: "high", version: 3, config: { ...emptyConfig(), initial_prompt: "Unseen newer prompt" } })];
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
});

it("adds, opens, edits and removes a ticket without navigating or changing task settings", async () => {
  rows = [makeTask({ source_url: "https://example.com/pr", config: { ...emptyConfig(), initial_prompt: "Keep prompt" } })];
  render(<App />);
  const add = await screen.findByRole("button", { name: "Add ticket" });
  expect(add.closest(".task-card")).toBeNull();
  fireEvent.click(add);
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(calls.some(c => c.path.endsWith("/ticket"))).toBe(false);
  fireEvent.click(add);
  const input = screen.getByLabelText("Ticket key or URL");
  fireEvent.change(input, { target: { value: "https://tracker.example/TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  const ticket = await screen.findByRole("link", { name: "TASK-123" });
  expect(ticket.getAttribute("href")).toBe("https://tracker.example/TASK-123");
  expect(ticket.getAttribute("title")).toBe("https://tracker.example/TASK-123");
  expect(ticket.getAttribute("target")).toBe("_blank");
  expect(ticket.getAttribute("rel")).toContain("noreferrer");
  expect(ticket.getAttribute("draggable")).toBe("false");
  expect(calls.find(c => c.path.endsWith("/ticket"))?.body).toEqual({ expected_version: 1, ticket_url: "https://tracker.example/TASK-123" });
  expect(rows[0].source_url).toBe("https://example.com/pr");
  expect(rows[0].config.initial_prompt).toBe("Keep prompt");
  expect(rows[0].position).toBe(1);
  expect(screen.queryByLabelText("Title")).toBeNull();
  await waitFor(() => expect((screen.getByRole("button", { name: "Edit ticket" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "Edit ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await screen.findByRole("button", { name: "Add ticket" });
  expect(rows[0].ticket_url).toBe("");
});
it("saves a card ticket while keeping the inspector title draft", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Draft title" } });
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Add ticket" }));
  const input = screen.getByLabelText("Ticket key or URL");
  fireEvent.change(input, { target: { value: " task-123 " } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await waitFor(() => expect(rows[0].ticket_url).toBe("https://st.yandex-team.ru/TASK-123"));
  expect((detail.getByLabelText("Title") as HTMLInputElement).value).toBe("Draft title");
  await waitFor(() => expect(detail.queryByText("Saving overview…")).toBeNull());
  await waitFor(() => expect(detail.queryByRole("button", { name: "Reload latest overview" })).toBeNull());
  fireEvent.blur(detail.getByLabelText("Title"));
  await waitFor(() => expect(rows[0].title).toBe("Draft title"));
  expect(rows[0].ticket_url).toBe("https://st.yandex-team.ru/TASK-123");
});
it("preserves ticket drafts across unrelated versions and fences external ticket edits", async () => {
  const original = makeTask({ ticket_url: "https://tracker.example/TASK-123" });
  const save = vi.fn(async (_url: string, version: number) => compactTask({ ...original, version: version + 1 }));
  const view = render(<TicketControl task={original} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-456" } });
  view.rerender(<TicketControl task={{ ...original, version: 2, title: "Updated title" }} busy={false} onSave={save} />);
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("https://tracker.example/TASK-456");
  view.rerender(<TicketControl task={{ ...original, version: 3, ticket_url: "https://tracker.example/TASK-789" }} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  expect(save).not.toHaveBeenCalled();
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("https://tracker.example/TASK-456");
  fireEvent.click(screen.getByRole("button", { name: "Reload latest ticket" }));
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("https://tracker.example/TASK-789");
});
it("does not grant a concurrent ticket save reply to the submitted draft", async () => {
  const original = makeTask({ ticket_url: "https://tracker.example/TASK-123" });
  const concurrent = compactTask({ ...original, ticket_url: "https://tracker.example/TASK-789", version: 3 });
  const save = vi.fn(async () => concurrent);
  const view = render(<TicketControl task={original} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-456" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await screen.findByText(/ticket changed after saving/);
  view.rerender(<TicketControl task={concurrent} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  expect(save).toHaveBeenCalledTimes(1);
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("https://tracker.example/TASK-456");
});
it("retains ticket typing during pending saves and rejects non HTTP URLs", async () => {
  const original = makeTask();
  let resolve!: (value: ReturnType<typeof compactTask>) => void;
  const held = new Promise<ReturnType<typeof compactTask>>(done => { resolve = done; });
  const save = vi.fn(async () => held);
  const view = render(<TicketControl task={original} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Add ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "javascript:alert(1)" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  expect(save).not.toHaveBeenCalled();
  for (const url of ["https://user:password@tracker.example/TASK-123", "https:tracker.example/TASK-123", "//tracker.example/TASK-123"]) {
    fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: url } });
    fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
    expect(save).not.toHaveBeenCalled();
  }
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-456" } });
  const saved = compactTask({ ...original, ticket_url: "https://tracker.example/TASK-123", version: 2 });
  resolve(saved);
  view.rerender(<TicketControl task={saved} busy={false} onSave={save} />);
  await waitFor(() => expect(screen.queryByRole("button", { name: "Reload latest ticket" })).toBeNull());
  expect((screen.getByLabelText("Ticket key or URL") as HTMLInputElement).value).toBe("https://tracker.example/TASK-456");
});
it("does not advance unseen full settings from a newer compact ticket reply", async () => {
  window.history.replaceState(null, "", "/?task=task-1");
  const original = vi.mocked(fetch).getMockImplementation()!;
  let waiting = false;
  let resolve!: (value: Response) => void;
  const held = new Promise<Response>(done => { resolve = done; });
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (String(path).endsWith("/ticket") && options?.method === "POST") {
      rows = [makeTask({ version: 3, source_url: "https://example.com/new-source", ticket_url: "https://tracker.example/TASK-123", updated_at: "2026-01-02T12:00:00Z", config: { ...emptyConfig(), initial_prompt: "External prompt" } })];
      waiting = true;
      return { ok: true, status: 200, json: async () => compactTask(rows[0]) } as Response;
    }
    if (waiting && path === "/v1/tasks/task-1") {
      if (!options?.method || options.method === "GET") return held;
      if (options.method === "PATCH") {
        calls.push({ path, method: "PATCH", body: JSON.parse(options.body as string) });
        return { ok: false, status: 409, json: async () => ({ error: "Stale detail version" }) } as Response;
      }
    }
    return original(path, options);
  });
  render(<App />);
  fireEvent.change(await screen.findByLabelText("Title"), { target: { value: "Keep title draft" } });
  const detail = within(screen.getByRole("complementary", { name: "Task details and settings" }));
  fireEvent.click(screen.getByRole("button", { name: "Add ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket key or URL"), { target: { value: "https://tracker.example/TASK-123" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await screen.findByRole("link", { name: "TASK-123" });
  await waitFor(() => expect(detail.queryByText("Saving overview…")).toBeNull());
  fireEvent.blur(detail.getByLabelText("Title"));
  fireEvent.click(document.querySelector(".task-card")!);
  await detail.findByText("Stale detail version");
  expect(calls.find(c => c.method === "PATCH")?.body).toMatchObject({ expected_version: 1 });
  waiting = false;
  resolve({ ok: true, status: 200, json: async () => rows[0] } as Response);
  await detail.findByRole("link", { name: /Open source/ });
  await waitFor(() => expect(detail.queryByText("Saving overview…")).toBeNull());
  await waitFor(() => expect(detail.queryByRole("button", { name: "Reload latest overview" })).toBeNull());
  fireEvent.click(detail.getByRole("button", { name: "Retry overview save" }));
  await waitFor(() => expect(rows[0].title).toBe("Keep title draft"));
  expect(rows[0].config.initial_prompt).toBe("External prompt");
  expect(rows[0].ticket_url).toBe("https://tracker.example/TASK-123");
});

it("adds a merged Done rule and preserves its conflicting draft", async () => {
  const initial = defaultPolling(); initial.config.pr_id = "123";
  const t = makeTask({ polling: initial });
  const save = vi.fn(async input => ({ ...t, ...input, version: 2 }));
  const view = render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: '+ Add rule' }));
  fireEvent.change(ruleSource(1), { target: { value: '123' } });
  const cards = document.querySelectorAll('.polling-rule');
  const card = within(cards[1] as HTMLElement);
  fireEvent.click(card.getAllByRole('button', { description: 'Rule events' })[0]);
  chooseOption(card.getByLabelText('Event 1.1'), 'pr_merged');
  fireEvent.click(card.getByRole('button', { name: 'Remove event 2.1' }));
  fireEvent.click(card.getByRole('combobox', { name: 'After-event status' }));
  fireEvent.click(screen.getByRole('option', { name: 'Done' }));
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].polling.config.rules[1]).toMatchObject({ config: { condition_groups: [['pr_merged']] }, action: { type: 'return_task', column: 'done' } });
  view.rerender(<WorkflowForm task={{ ...t, version: 3, description: 'external', config: { ...t.config, initial_prompt: 'External' } }} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  expect(await screen.findByRole('button', { name: 'Reload latest settings' })).toBeTruthy();
  expect(save).toHaveBeenCalledOnce();
});
it.each(['pr_review_source', 'pr_changes_source', 'cron'])('copies independent child rules for %s', async type => {
  const { SourceEditor } = await import('./SourceEditor');
  const task = sourceTask(); task.polling = defaultPolling(type);
  task.polling.action.child_definition = { title: 'Child', description: '', config: { ...emptyConfig(), initial_prompt: 'Work', continuation_prompt: 'Follow up' } };
  const save = vi.fn(async (polling: Polling) => makeTask({ polling, version: 4 }));
  render(<SourceEditor task={task} busy={false} onSave={save} />);
  fireEvent.click(screen.getByLabelText('Copy waiting rules'));
  if (type === 'cron') fireEvent.change(ruleSource(), { target: { value: '123' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  const waiting = save.mock.calls[0][0].action.child_definition!.polling!;
  expect(waiting.type).toBe('rules');
  expect(waiting.config.rules).toHaveLength(type === 'cron' ? 1 : 2);
  if (type !== 'cron') expect(waiting.config.rules![1].action.column).toBe('done');
});
it('fences source drafts after a newer concurrent save reply and reloads authoritative settings', async () => {
  const { SourceEditor } = await import('./SourceEditor');
  const original = sourceTask();
  const concurrent = structuredClone(original); concurrent.version += 2;
  concurrent.polling!.action.child_definition!.config.initial_prompt = 'External instruction';
  const save = vi.fn(async () => concurrent);
  const view = render(<SourceEditor task={original} busy={false} onSave={save} />);
  fireEvent.change(initialPrompt(), { target: { value: 'Local instruction' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  view.rerender(<SourceEditor task={concurrent} busy={false} onSave={save} />);
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  expect(save).toHaveBeenCalledOnce();
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe('Local instruction');
  fireEvent.click(screen.getByRole('button', { name: 'Reload latest source' }));
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe('External instruction');
});
it('copies PR feedback waiting defaults with an editable detected PR placeholder', async () => {
  const { SourceEditor } = await import('./SourceEditor');
  const t = sourceTask(); t.polling!.type = 'pr_changes_source';
  const save = vi.fn(async (polling: Polling, _enabled: boolean, version: number) => makeTask({ polling, version: version + 1 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  fireEvent.click(screen.getByLabelText('Copy waiting rules'));
  fireEvent.change(rulePrompt(), { target: { value: 'Follow up' } });
  const id = ruleSource() as HTMLInputElement;
  expect(id.value).toBe('{{pr_id}}'); expect(id.readOnly).toBe(false);
  expect(screen.queryByRole('link', { name: /Open PR/ })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect((save.mock.calls[0] as unknown as [Polling])[0].action.child_definition!.polling!.config.rules![0].config.condition_groups).toEqual([['all_resolved'], ['request_changes']]);
});
it('adopts normalized source settings while retaining fields typed during the save', async () => {
  const { SourceEditor } = await import('./SourceEditor');
  const original = sourceTask(); let resolve!: (task: Task) => void;
  const held = new Promise<Task>(done => { resolve = done; });
  const save = vi.fn(async (_polling: Polling) => held);
  render(<SourceEditor task={original} busy={false} onSave={save} />);
  fireEvent.change(initialPrompt(), { target: { value: 'Submitted prompt' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  fireEvent.change(initialPrompt(), { target: { value: 'Typed while saving' } });
  fireEvent.click(screen.getByRole('button', { name: 'Execution settings' }));
  fireEvent.change(screen.getByLabelText('Model'), { target: { value: 'new-model' } });
  const saved = { ...original, version: original.version + 1, polling: structuredClone(save.mock.calls[0][0]) };
  saved.polling!.action.child_definition!.config.execution.cwd = '/workspace/project';
  saved.polling!.action.child_definition!.config.execution.model = 'daemon-default';
  resolve(saved);
  await waitFor(() => expect((screen.getByLabelText('Working directory') as HTMLInputElement).value).toBe('/workspace/project'));
  expect((initialPrompt() as HTMLTextAreaElement).value).toBe('Typed while saving');
  expect((screen.getByLabelText('Model') as HTMLInputElement).value).toBe('new-model');
  save.mockImplementationOnce(async polling => ({ ...saved, version: saved.version + 1, polling }));
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1][0].action.child_definition!.config.execution.cwd).toBe('/workspace/project');
});
it("keeps feedback discovery and child event expressions independent", async () => {
  const { SourceEditor } = await import("./SourceEditor");
  const original = sourceTask(); original.polling = { ...original.polling!, type: "pr_changes_source" };
  const save = vi.fn(async (polling: Polling) => ({ ...original, polling, version: original.version + 1 }));
  render(<SourceEditor task={original} busy={false} onSave={save} />);
  sourcePanel('Source events');
  fireEvent.click(screen.getByRole('button', { name: '+ OR event' }));
  chooseOption(screen.getByLabelText('Event 2.1'), 'merge_checks_failed');
  fireEvent.click(screen.getByLabelText('Copy waiting rules'));
  const card = within(document.querySelector('.source-child-rules .polling-rule') as HTMLElement);
  fireEvent.click(card.getAllByRole('button', { description: 'Rule events' })[0]);
  fireEvent.click(card.getByRole('button', { name: '+ OR event' }));
  chooseOption(card.getByLabelText('Event 3.1'), 'merge_checks_failed');
  fireEvent.change(rulePrompt(), { target: { value: 'Inspect PR feedback and merge checks' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].config.condition_groups).toEqual([['request_changes'], ['merge_checks_failed']]);
  expect(save.mock.calls[0][0].action.child_definition?.polling?.config.rules?.[0].config.condition_groups).toContainEqual(['merge_checks_failed']);
  expect(original.polling.config.check_merge_failures).toBeUndefined();
});

function ruleSource(index=0) {
 const trigger=screen.getAllByRole('button',{description:'Rule source'})[index];
 if(trigger.getAttribute('aria-expanded')!=='true')fireEvent.click(trigger);
 return within(trigger.closest('.polling-rule') as HTMLElement).getByLabelText('PR ID');
}
function rulePrompt(index=0) {
 const trigger=screen.getAllByRole('button',{description:'Prompt action'})[index];
 if(trigger.getAttribute('aria-expanded')!=='true')fireEvent.click(trigger);
 return within(trigger.closest('.polling-rule') as HTMLElement).getByLabelText('Continuation prompt');
}

function sourcePanel(description: string) {
 const trigger=screen.getAllByRole('button',{description})[0];
 if(trigger.getAttribute('aria-expanded')!=='true')fireEvent.click(trigger);
}
function initialPrompt() {
 if(screen.queryByRole('button',{description:'Initial prompt action'})) sourcePanel('Initial prompt action');
 return screen.getByLabelText('Initial prompt');
}
async function findInitialPrompt() {
 await waitFor(()=>expect(screen.queryByLabelText('Initial prompt') || screen.queryByRole('button',{description:'Initial prompt action'})).toBeTruthy());
 return initialPrompt();
}
function chooseSource(option: string) {
 sourcePanel('Source settings');
 fireEvent.click(screen.getByRole('combobox',{name:'Event source'}));
 fireEvent.click(screen.getByRole('option',{name:option}));
}


it.each([
  ["12345", "Linked PR"],
  ["https://a.yandex-team.ru/review/12345", "Linked PR"],
  ["TASK-456", "Linked ticket"],
  ["https://st.yandex-team.ru/TASK-456", "Linked ticket"],
  ["  task-456\u00a0", "Linked ticket"],
  ["Description match", "Unlinked task"],
])("searches card text and linked references for %s", async (query, title) => {
  rows = [
    makeTask({ id: "pr", title: "Linked PR", description: "", source_url: "https://a.yandex-team.ru/review/12345" }),
    makeTask({ id: "ticket", title: "Linked ticket", description: "", ticket_url: "https://st.yandex-team.ru/TASK-456" }),
    makeTask({ id: "unlinked", title: "Unlinked task", description: "Description match" }),
  ];
  render(<App />);
  await screen.findByText("Linked PR");
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: query } });
  const column = screen.getByRole("region", { name: "Active tasks" });
  expect(within(column).getByText(title)).toBeTruthy();
  expect(column.querySelectorAll("[data-task-id]")).toHaveLength(1);
  expect(calls.some(c => /^\/v1\/tasks\/[^/]+$/.test(c.path))).toBe(false);
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "not-a-matching-reference" } });
  expect(column.querySelectorAll("[data-task-id]")).toHaveLength(0);
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "  " } });
  expect(column.querySelectorAll("[data-task-id]")).toHaveLength(3);
});


it("keeps reconnect and focus local without board presence requests",async()=>{
 let stream!:{onopen:null|(()=>void);onerror:null|(()=>void)};
 vi.stubGlobal("EventSource",class{onopen=null;onerror=null;constructor(){stream=this}addEventListener(){}close(){}});
 render(<App/>);await screen.findByRole("button",{name:/TASK Review the next revision/});
 fireEvent.focus(window);stream.onerror?.();stream.onopen?.();
 await waitFor(()=>expect(calls.filter(c=>c.path==="/v1/task-cards").length).toBeGreaterThan(1));
 expect(vi.mocked(fetch).mock.calls.some(([path])=>path==="/v1/board-presence")).toBe(false);
 expect(calls.every(c=>c.method==="GET")).toBe(true);
});
