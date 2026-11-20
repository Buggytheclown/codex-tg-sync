// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { App, TaskCard } from "./App";
import { TaskRelations } from "./TaskRelations";
import { PRControl } from "./PRControl";
import { personalBoardLayout, PRLaneHeader, type PersonalBoard } from "./PersonalPRBoard";
import { compactTask, emptyConfig, type Task } from "./model";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const task = (id: string, extra: Partial<Task> = {}): Task => ({
  id, title: id, description: "Description", card_type: "task", column: "todo", position: 0,
  thread_id: "", source_url: "", source_key: "", config: emptyConfig(), version: 1,
  created_at: "", updated_at: "", requests: [], ...extra,
});

it("keeps Task type with a chat and shows linked PRs as independent one-line selections", () => {
  const parent = compactTask(task("Development", { thread_id: "dev-chat", ticket_url: "https://st.yandex-team.ru/TEAM-42" }));
  const pr = compactTask(task("Fixes", { card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42", parent_task_id: parent.id, column: "polling" }));
  const selectParent = vi.fn(), selectPR = vi.fn();
  render(<TaskCard task={parent} selected={false} onSelect={selectParent} onTicket={vi.fn()} linkedPRs={[pr]} onSelectPR={selectPR} />);
  expect(screen.getByText("TASK")).toBeTruthy();
  expect(screen.queryByText("Add PR")).toBeNull();
  const row = screen.getByRole("button", { name: "Open PR #42 · Polling" });
  expect(within(row).getByText("#42")).toBeTruthy();
  expect(within(row).getByText("Polling").querySelector(".column-dot")).toBeTruthy();
  expect(within(row).queryByText("Fixes")).toBeNull();
  fireEvent.click(row);
  expect(selectPR).toHaveBeenCalledWith(pr);
  expect(selectParent).not.toHaveBeenCalled();
});

it("shows Arc status next to the full PR footer link without Tracker", () => {
  const pr = compactTask(task("Fixes", { card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42", pr_status: { label: "Waiting for changes", lifecycle: "open", common_status: "waiting_for_changes", stale: true, unavailable: false, last_attempt_at: "", last_success_at: "" } }));
  const { container } = render(<TaskCard task={pr} selected={false} onSelect={vi.fn()} onTicket={vi.fn()} />);
  expect(screen.getByText("PR")).toBeTruthy();
  expect(screen.queryByText("Add ticket")).toBeNull();
  const footer = container.querySelector(".card-controls")!;
  expect(within(footer as HTMLElement).getByText("Waiting for changes")).toBeTruthy();
  expect(within(footer as HTMLElement).getByRole("link", { name: "Arcanum PR #42" })).toBeTruthy();
  expect(screen.getByLabelText("Arc status is stale")).toBeTruthy();
});

it("renders conflicts as a red status in both PR headers and card footers", () => {
  const status = {
    label: "Unknown · conflicts", lifecycle: "open", common_status: "conflicts",
    stale: false, unavailable: false, last_attempt_at: "", last_success_at: "",
  };
  const pr = compactTask(task("Fixes", { card_type: "pr", arcanum_pr_id: "42", pr_status: status }));
  render(<>
    <PRLaneHeader pr={{ id: "42", summary: "PR with conflicts", updated_at: "2026-01-01T12:00:00Z", ...status }} collapsedOnly />
    <TaskCard task={pr} selected={false} onSelect={vi.fn()} />
  </>);
  const badges = screen.getAllByText("Conflicts", { exact: true });
  expect(badges).toHaveLength(2);
  expect(badges.every(badge => badge.classList.contains("arc-status-danger"))).toBe(true);
  expect(screen.queryByText("Unknown · conflicts")).toBeNull();
});

it("keeps PR rows visible under a searched Task and navigates between the two chats", async () => {
  const parent = task("development", { title: "Development", column: "todo", thread_id: "development-chat", ticket_url: "https://st.yandex-team.ru/TEAM-42" });
  const pr = task("fix-review", { title: "Fix review", card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42", thread_id: "review-chat", parent_task_id: parent.id, column: "inbox" });
  let rows = [parent, pr];
  window.history.replaceState(null, "", "/"); window.localStorage.clear();
  vi.stubGlobal("EventSource", class { onmessage = null; onopen = null; onerror = null; addEventListener() {} close() {} });
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const path = String(input); let result: unknown = [];
    if (path === "/v1/task-cards") result = rows.map(row => compactTask(row));
    else if (path.endsWith("/move")) {
      const body = JSON.parse(String(init?.body));
      rows = rows.map(row => path.includes(encodeURIComponent(row.id)) ? { ...row, column: body.column, version: row.version + 1 } : row);
      result = rows.find(row => path.includes(encodeURIComponent(row.id)));
    } else if (!path.endsWith("/events")) result = rows.find(row => path === `/v1/tasks/${row.id}`);
    return { ok: true, status: 200, json: async () => result };
  }));
  render(<App />);
  await screen.findByRole("button", { name: "Open PR #42 · Inbox" });
  expect(screen.queryByRole("region", { name: "Review column" })).toBeNull();
  for (const query of ["42", "https://a.yandex-team.ru/review/42", "https://arcanum.yandex-team.ru/review/42/details"]) {
    fireEvent.change(screen.getByPlaceholderText(/Find a task/), { target: { value: query } });
    expect(screen.getByRole("button", { name: /PR Fix review/ })).toBeTruthy();
  }
  fireEvent.change(screen.getByPlaceholderText(/Find a task/), { target: { value: "Development" } });
  expect(screen.queryByRole("button", { name: /PR Fix review/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Open PR #42 · Inbox" }));
  await waitFor(() => expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Fix review"));
  expect(screen.getByLabelText("Open development chat").getAttribute("href")).toContain("development-chat");
  fireEvent.click(screen.getByRole("combobox", { name: "Move task" }));
  expect(screen.queryByRole("option", { name: "Review" })).toBeNull();
  fireEvent.click(screen.getByRole("option", { name: "TODO" }));
  await screen.findByRole("button", { name: "Open PR #42 · TODO" });
  expect(rows[0].column).toBe("todo");
  expect(rows[1].thread_id).toBe("review-chat");
  fireEvent.click(screen.getByRole("button", { name: "Development" }));
  await waitFor(() => expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Development"));
  fireEvent.click(screen.getByRole("combobox", { name: "Move task" }));
  expect(screen.queryByRole("option", { name: "Review" })).toBeNull();
  expect(rows[0].thread_id).toBe("development-chat");
});

it("accepts another supported PR URL format without reporting a false save conflict", async () => {
  const pr = task("PR", { card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42" });
  const save = vi.fn(async (url: string) => ({ ...pr, source_url: url, version: 2 }));
  render(<PRControl task={compactTask(pr)} onSave={save} busy={false} />);
  fireEvent.click(screen.getByRole("button", { name: "Edit PR" }));
  fireEvent.change(screen.getByLabelText("PR ID or URL"), { target: { value: "https://arcanum.yandex-team.ru/review/42/details" } });
  fireEvent.click(screen.getByRole("button", { name: "Save PR" }));
  await waitFor(() => expect(screen.queryByLabelText("PR ID or URL")).toBeNull());
  expect(save).toHaveBeenCalledWith("https://a.yandex-team.ru/review/42", 1);
  expect(screen.queryByRole("alert")).toBeNull();
});

it("preserves a relationship draft on conflict and requires explicit reload of its version", async () => {
  const parent = compactTask(task("Development"));
  const pr = task("Fixes", { card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42" });
  const save = vi.fn().mockRejectedValueOnce(new Error("This card changed")).mockResolvedValue(undefined);
  const { rerender } = render(<TaskRelations task={pr} cards={[parent, compactTask(pr)]} busy={false} onSelect={vi.fn()} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Link Task" }));
  fireEvent.click(screen.getByRole("combobox", { name: "Parent Task" }));
  fireEvent.click(screen.getByRole("option", { name: "Development" }));
  fireEvent.click(screen.getByRole("button", { name: "Save Task link" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("combobox", { name: "Parent Task" }).textContent).toContain("Development");
  const newer = { ...pr, version: 2 };
  rerender(<TaskRelations task={newer} cards={[parent, compactTask(newer)]} busy={false} onSelect={vi.fn()} onSave={save} />);
  fireEvent.click(screen.getByRole("button", { name: "Reload latest link" }));
  fireEvent.click(screen.getByRole("button", { name: "Save Task link" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1][0].version).toBe(2);
  expect(save.mock.calls[1][1]).toBe(parent.id);
});

it("groups open PRs across filters and catches up on focus without losing card drafts", async () => {
  const rows = [
    task("development", { title: "Development", column: "todo" }),
    task("review-fixes", { title: "Review fixes", card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42", parent_task_id: "development", column: "inbox" }),
    task("reading", { title: "Morning reading", card_type: "schedule", column: "polling" }),
    task("done-task", { title: "Finished development", column: "done", done_at: "2026-01-02T12:00:00Z" }),
    task("done-pr", { title: "Finished review", card_type: "pr", arcanum_pr_id: "43", source_url: "https://a.yandex-team.ru/review/43", column: "done", done_at: "2026-01-02T12:00:00Z" }),
    task("legacy", { title: "Legacy task", card_type: undefined }),
    task("source", { title: "Review source", card_type: "", polling: { type: "arcanum_review", mode: "repeat", config: {}, action: { type: "create_task" } } }),
  ];
  window.history.replaceState(null, "", "/"); window.localStorage.clear();
  vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
  const pr = (id: string, summary: string, updated_at: string) => ({ id, summary, updated_at, label: "Waiting for review", common_status: "waiting_for_review" });
  const outbound = pr("42", "Implementation PR", "2026-01-01T10:00:00Z");
  const shared = pr("42", "Updated implementation PR", "2026-01-01T11:00:00Z");
  const onlyAssigned = pr("44", "Review without a card", "2026-01-02T10:00:00Z");
  let lists = {
    outgoing: { status: "current", items: [outbound] },
    assigned: { status: "current", items: [shared, onlyAssigned] },
  };
  let listUnavailable = true;
  const fetchMock = vi.fn(async (input: string, _init?: RequestInit) => {
    const path = String(input);
    if (path === "/v1/personal-prs" && listUnavailable) {
      return { ok: false, status: 503, json: async () => ({ error: "unavailable" }) };
    }
    const result = path === "/v1/personal-prs" ? lists : path === "/v1/task-cards?column=done" ? rows.filter(row=>row.column==="done").map(row=>compactTask(row)) : path === "/v1/task-cards" ? rows.filter(row=>row.column!=="done").map(row => compactTask(row)) : path.endsWith("/events") ? [] : rows.find(row => path === `/v1/tasks/${row.id}`);
    return { ok: true, status: path === "/v1/board-presence" ? 204 : 200, json: async () => result };
  });
  vi.stubGlobal("fetch", fetchMock);
  render(<App />);
  await screen.findByRole("button", { name: /TASK Development/ });
  await screen.findByText("Outgoing · PR list unavailable");
  listUnavailable = false;
  fireEvent.focus(window);
  await screen.findByRole("link", { name: "Open Arcanum PR #44" });
  const chip = (label: string) => within(screen.getByRole("group", { name: "PR filter" })).getByRole("button", { name: label });
  const toggle = (label: string) => {
    const control = chip(label);
    fireEvent(control, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
    fireEvent.click(control);
  };
  const headers = () => screen.getAllByRole("link", { name: /Open Arcanum PR/ }).map(link => link.textContent);
  expect(headers()).toEqual(["#44", "#42"]);
  expect(screen.getByText("Updated implementation PR")).toBeTruthy();
  const lane42 = screen.getByRole("link", { name: "Open Arcanum PR #42" }).closest<HTMLElement>(".pr-lane")!;
  expect(within(lane42).getByRole("button", { name: /TASK Development/ })).toBeTruthy();
  expect(within(lane42).getByRole("button", { name: /PR Review fixes/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Show Done" }));
  await screen.findByRole("button", { name: /TASK Finished development/ });
  toggle("Assigned");
  expect(chip("Assigned").getAttribute("aria-pressed")).toBe("false");
  expect(chip("Outgoing").getAttribute("aria-pressed")).toBe("true");
  expect(chip("w/o PRs").getAttribute("aria-pressed")).toBe("true");
  expect(screen.getByRole("button", { name: /TASK Legacy task/ })).toBeTruthy();
  toggle("w/o PRs");
  expect(headers()).toEqual(["#42"]);
  expect(screen.queryByRole("button", { name: /TASK Legacy task/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Open PR #42 · Inbox" }));
  const title = await screen.findByLabelText("Title");
  expect((title as HTMLInputElement).value).toBe("Review fixes");
  fireEvent.change(title, { target: { value: "Unsaved review notes" } });
  toggle("Outgoing");
  expect(screen.getByText("Select at least one category.")).toBeTruthy();
  toggle("w/o PRs");
  expect(new URLSearchParams(window.location.search).get("task")).toBe("review-fixes");
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Unsaved review notes");
  expect(screen.getByRole("button", { name: /TASK Legacy task/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /TASK Finished development/ })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /PR Finished review/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /TASK Development/ })).toBeNull();
  expect(screen.getByRole("button", { name: /SCHEDULE Morning reading/ })).toBeTruthy();
  toggle("w/o PRs");
  toggle("Assigned");
  expect(headers()).toEqual(["#44", "#42"]);
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "Development" } });
  expect(headers()).toEqual(["#42"]);
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "" } });
  toggle("Outgoing");
  toggle("w/o PRs");
  expect(screen.getByRole("button", { name: /PR Finished review/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /Review source/ })).toBeTruthy();
  lists = { ...lists, outgoing: { status: "current", items: [outbound, pr("45", "Opened during absence", "2026-01-03T10:00:00Z")] } };
  fireEvent.focus(window);
  await screen.findByRole("link", { name: "Open Arcanum PR #45" });
  expect(headers()).toEqual(["#45", "#44", "#42"]);
  const card = screen.getByRole("button", { name: /PR Review fixes/ });
  const dataTransfer = { setData: vi.fn(), effectAllowed: "", dropEffect: "" };
  fireEvent.dragStart(card, { dataTransfer });
  expect((chip("Outgoing") as HTMLButtonElement).disabled).toBe(true);
  const otherTodo = screen.getAllByRole("region", { name: "TODO column" }).find(column => !column.closest(".pr-lane"))!;
  fireEvent.dragOver(otherTodo, { dataTransfer });
  fireEvent.drop(otherTodo, { dataTransfer });
  fireEvent.dragEnd(card);
  expect((chip("Outgoing") as HTMLButtonElement).disabled).toBe(false);
  const taskWrites = fetchMock.mock.calls.filter(([path, ...rest]) => String(path).startsWith("/v1/tasks") && (rest[0] as RequestInit | undefined)?.method && (rest[0] as RequestInit).method !== "GET");
  expect(taskWrites).toHaveLength(0);
});


it("derives ticket grouping before filtering, with saved PR links taking precedence", () => {
  const pr = (id: string, issues: string[], updated_at: string, summary = "Open PR") => ({
    id, issues, summary, updated_at, label: "Waiting for review", common_status: "waiting_for_review",
  });
  const board: PersonalBoard = {
    outgoing: {
      status: "current",
      items: [
        pr("41", ["PLAN-2", "TEAM-42"], "2026-01-01T10:00:00Z"),
        pr("43", [], "2026-01-01T09:00:00Z", "TEAM-42 in summary only"),
      ],
    },
    assigned: { status: "stale", items: [pr("42", ["team-42"], "2026-01-01T11:00:00Z")] },
  };
  const tickets = [
    compactTask(task("matching", { ticket_url: "https://st.yandex-team.ru/team-42/?view=full#comment", card_type: undefined })),
    compactTask(task("wrong-host", { ticket_url: "https://example.com/TEAM-42" })),
    compactTask(task("wrong-path", { ticket_url: "https://st.yandex-team.ru/a/TEAM-42" })),
    compactTask(task("prefix-only", { ticket_url: "https://st.yandex-team.ru/TEAM-421" })),
    compactTask(task("explicit", { ticket_url: "https://st.yandex-team.ru/TEAM-42", arcanum_pr_id: "43" })),
    compactTask(task("parent", { ticket_url: "https://st.yandex-team.ru/TEAM-42" })),
    compactTask(task("outside-parent", { ticket_url: "https://st.yandex-team.ru/TEAM-42" })),
    compactTask(task("schedule", { ticket_url: "https://st.yandex-team.ru/TEAM-42", card_type: "schedule" })),
  ];
  const relations = [
    ...tickets,
    compactTask(task("archived-feedback", { card_type: "pr", arcanum_pr_id: "43", parent_task_id: "parent", column: "done" })),
    compactTask(task("outside-feedback", { card_type: "pr", arcanum_pr_id: "99", parent_task_id: "outside-parent", column: "done" })),
  ];
  const layout = personalBoardLayout(board, ["outgoing", "assigned", "unlinked"], tickets, relations, "");
  expect(layout.laneByCard.get("matching")).toBe("42");
  expect(layout.lanes.find(lane => lane.pr.id === "41")?.references.map(card => card.id)).toEqual(["matching"]);
  expect(layout.laneByCard.get("explicit")).toBe("43");
  expect(layout.laneByCard.get("parent")).toBe("43");
  expect(layout.loose.map(card => card.id)).toEqual(["wrong-host", "wrong-path", "prefix-only", "outside-parent", "schedule"]);
  const unlinked = personalBoardLayout(board, ["unlinked"], tickets, relations, "");
  expect(unlinked.loose.map(card => card.id)).toEqual(["wrong-host", "wrong-path", "prefix-only", "schedule"]);
  const outgoing = personalBoardLayout(board, ["outgoing", "unlinked"], tickets, relations, "matching");
  expect(outgoing.laneByCard.get("matching")).toBe("41");
  expect(outgoing.lanes.map(lane => lane.pr.id)).toEqual(["41"]);
});

it("regroups a stored Task after either a successful ticket save or arrival of a PR", async () => {
  const initial = task("ticket-added", { title: "Ticket added after PR" });
  const existing = task("pr-arrives", { title: "PR opened later", ticket_url: "https://st.yandex-team.ru/TEAM-72" });
  let rows = [initial, existing];
  const pr = (id: string, key: string) => ({
    id, summary: "A PR without a local card " + id, issues: [key],
    updated_at: "2026-01-01T10:00:00Z", label: "Draft", common_status: "draft",
  });
  let lists: PersonalBoard = {
    outgoing: { status: "current", items: [pr("71", "TEAM-71")] },
    assigned: { status: "current", items: [] },
  };
  let releaseSave = () => {};
  const pendingClear = new Promise<void>(done => { releaseSave = done; });
  window.history.replaceState(null, "", "/");
  window.localStorage.clear();
  vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    let result: unknown = [];
    if (path === "/v1/personal-prs") result = lists;
    if (path === "/v1/task-cards") result = rows.map(row => compactTask(row));
    if (path === "/v1/tasks/ticket-added/ticket") {
      const { ticket_url } = JSON.parse(String(init?.body));
      if (!ticket_url) await pendingClear;
      rows = rows.map(row => row.id === initial.id ? { ...row, ticket_url, version: row.version + 1 } : row);
      result = compactTask(rows[0]);
    }
    return { ok: true, status: 200, json: async () => result };
  });
  vi.stubGlobal("fetch", fetchMock);
  render(<App />);
  const lane = (id: string) => screen.getByRole("link", { name: "Open Arcanum PR #" + id }).closest<HTMLElement>(".pr-lane")!;
  const wrapper = () => screen.getByRole("button", { name: /TASK Ticket added after PR/ }).closest<HTMLElement>(".card-with-link")!;
  const draftWrapper = () => screen.getByRole("button", { name: /TASK PR opened later/ }).closest<HTMLElement>(".card-with-link")!;
  await screen.findByRole("link", { name: "Open Arcanum PR #71" });
  expect(wrapper().closest(".pr-lane")).toBeNull();
  fireEvent.click(within(wrapper()).getByRole("button", { name: "Add ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket URL"), { target: { value: "team-71" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  await waitFor(() => expect(within(lane("71")).getByRole("button", { name: /TASK Ticket added after PR/ })).toBeTruthy());
  expect(wrapper().closest("[data-column]")?.getAttribute("data-column")).toBe("todo");

  fireEvent.click(within(draftWrapper()).getByRole("button", { name: "Link Codex: no chat linked" }));
  fireEvent.change(screen.getByLabelText("Codex chat for PR opened later"), { target: { value: "unsaved-chat" } });
  lists = { ...lists, assigned: { status: "current", items: [pr("72", "TEAM-72")] } };
  fireEvent.focus(window);
  await screen.findByRole("link", { name: "Open Arcanum PR #72" });
  expect(draftWrapper().closest(".pr-lane")).toBeNull();
  expect((screen.getByLabelText("Codex chat for PR opened later") as HTMLInputElement).value).toBe("unsaved-chat");
  fireEvent.click(within(draftWrapper()).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(within(lane("72")).getByRole("button", { name: /TASK PR opened later/ })).toBeTruthy());
  fireEvent.click(within(screen.getByRole("group", { name: "PR filter" })).getByRole("button", { name: "Assigned" }));
  expect(screen.queryByRole("button", { name: /TASK PR opened later/ })).toBeNull();
  fireEvent.click(within(wrapper()).getByRole("button", { name: "Edit ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket URL"), { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save ticket" }));
  fireEvent.change(screen.getByLabelText("Ticket URL"), { target: { value: "TEAM-73" } });
  releaseSave();
  await waitFor(() => expect((screen.getByRole("button", { name: "Save ticket" }) as HTMLButtonElement).disabled).toBe(false));
  expect((screen.getByLabelText("Ticket URL") as HTMLInputElement).value).toBe("TEAM-73");
  expect(wrapper().closest(".pr-lane")).toBe(lane("71"));
  fireEvent.click(within(wrapper()).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(wrapper().closest(".pr-lane")).toBeNull());
  const writes = fetchMock.mock.calls.filter(([, init]) => init?.method === "POST");
  expect(writes.map(([path]) => path)).toEqual(["/v1/tasks/ticket-added/ticket", "/v1/tasks/ticket-added/ticket"]);
});
