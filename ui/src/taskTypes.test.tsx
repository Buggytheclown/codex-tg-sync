// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { render } from "./testRender";
import { App, TaskCard } from "./App";
import { PRStatusBadge } from "./PRStatusBadge";
import { PRControl } from "./PRControl";
import { personalBoardLayout, PRLaneHeader, ReleaseGroupHeader, type PersonalBoard } from "./PersonalPRBoard";
import { compactTask, defaultPolling, emptyConfig, type CardPollingRule, type Column, type Task } from "./model";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const task = (id: string, extra: Partial<Task> = {}): Task => ({
  id, title: id, description: "Description", card_type: "task", column: "todo", position: 0,
  thread_id: "", source_url: "", source_key: "", config: emptyConfig(), version: 1,
  created_at: "", updated_at: "", requests: [], ...extra,
});

it("keeps the PR and its status out of a working card footer", () => {
  const pr = compactTask(task("Fixes", { card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42" }));
  render(<TaskCard task={pr} selected={false} onSelect={vi.fn()} onTicket={vi.fn()} />);
  expect(screen.getByText("PR")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Arcanum PR #42" })).toBeNull();
  expect(screen.queryByText("Add ticket")).toBeNull();
});

it("keeps the card brief in details and omits the issue list and update date from the PR heading", () => {
  const { container } = render(<>
    <PRLaneHeader pr={{ id: "42", summary: "TEAM-42 Fix retry", issues: ["TEAM-42", "TEAM-99"],
      updated_at: "2026-01-01T12:00:00Z", author: "author", reviewers: [{ name: "reviewer", action: "ship" }],
      common_status: "review_completed", label: "Review completed" }} roles={new Set()} section="outgoing" />
    <TaskCard task={compactTask(task("Check retry", { description: "Details of the retry" }))} selected={false} onSelect={vi.fn()} />
  </>);
  expect(screen.getByText("TEAM-42 Fix retry")).toBeTruthy();
  expect(screen.queryByRole("img", { name: "Author: author" })).toBeNull();
  expect(screen.getByRole("img", { name: "Reviewer: reviewer · Ship" })).toBeTruthy();
  expect(screen.getByText("Review completed")).toBeTruthy();
  expect(screen.queryByText(/TEAM-99/)).toBeNull();
  expect(container.querySelector(".pr-lane-heading time")).toBeNull();
  expect(screen.queryByText("Details of the retry")).toBeNull();
});

it("shows the participants for the current section and keeps PR actions independent of folding", () => {
  const pr = { id: "42", summary: "Fix retry", author: "author", reviewers: [{ name: "reviewer" }],
    common_status: "merged", label: "Merged" };
  const toggle = vi.fn(), moveDone = vi.fn();
  const shared = { pr, roles: new Set(["assigned", "outgoing"] as const),
    disclosure: { expanded: true, controls: "cards", toggle }, onMoveDone: moveDone };
  const { rerender } = render(<PRLaneHeader {...shared} section="assigned" />);
  expect(screen.queryByRole("img", { name: /Reviewer: reviewer/ })).toBeNull();
  fireEvent.click(screen.getByRole("img", { name: "Author: author" }));
  fireEvent.click(screen.getByText("Merged"));
  fireEvent.click(screen.getByText("Fix retry"));
  fireEvent.click(screen.getByRole("button", { name: "Fix retry", expanded: true }));
  fireEvent.click(screen.getByRole("link", { name: "Open Arcanum PR #42" }));
  fireEvent.click(screen.getByRole("button", { name: "Move all to Done" }));
  expect(toggle).toHaveBeenCalledTimes(4);
  expect(moveDone).toHaveBeenCalledOnce();
  rerender(<PRLaneHeader {...shared} section="outgoing" />);
  expect(screen.getByRole("img", { name: "Reviewer: reviewer · Waiting for review" })).toBeTruthy();
  expect(screen.queryByRole("img", { name: "Author: author" })).toBeNull();
  rerender(<PRLaneHeader {...shared} section="linked" />);
  expect(screen.getByRole("img", { name: "Author: author" })).toBeTruthy();
  expect(screen.getByRole("img", { name: "Reviewer: reviewer · Waiting for review" })).toBeTruthy();
});

it.each([
  ["sticky_ship", "Sticky ship"], ["block_merge", "Merge blocked"], ["comment", "Commented"],
  ["waiting_for_changes", "Waiting for changes"], ["needs_work", "Needs work"], ["review_in_progress", "Review in progress"],
  ["unknown", "Unknown review action"], ["new_action", "new_action"],
])("keeps the %s decision visible when the reviewer's photo fails to load", (action, label) => {
  render(<PRLaneHeader pr={{ id: "42", summary: "Review", reviewers: [{ name: "demo", action }],
    common_status: "open", label: "Open" }} roles={new Set()} section="outgoing" />);
  const avatar = screen.getByRole("img", { name: `Reviewer: demo · ${label}` });
  const photo = avatar.querySelector("img")!;
  expect(photo.getAttribute("src")).toBe("https://center.yandex-team.ru/user/avatar/demo/32/square");
  fireEvent.error(photo);
  expect(photo.hidden).toBe(true);
  expect(avatar.textContent).toContain("D");
  expect(avatar.querySelector("svg")).toBeTruthy();
});

it.each([
  ["conflicts", "Conflicts", "danger"],
  ["merging", "Merging", "info"],
  ["merge_failed", "Merge failed", "danger"],
  ["unknown", "Status unknown", "neutral"],
  ["future_value", "future_value", "neutral"],
])("renders %s consistently in PR headers and card details with older cached labels", (code, label, tone) => {
  const status = {
    label: `Unknown · ${code}`, lifecycle: "open", common_status: code,
    stale: false, unavailable: false, last_attempt_at: "", last_success_at: "",
  };
  const pr = compactTask(task("Fixes", { card_type: "pr", arcanum_pr_id: "42", pr_status: status }));
  render(<>
    <PRLaneHeader pr={{ id: "42", summary: "PR with conflicts", updated_at: "2026-01-01T12:00:00Z", ...status }} roles={new Set()} section="outgoing" />
    <PRStatusBadge task={pr} />
  </>);
  const badges = screen.getAllByText(label, { exact: true });
  expect(badges).toHaveLength(2);
  expect(badges.every(badge => badge.closest(`.arc-status-${tone}`) !== null)).toBe(true);
  expect(screen.queryByText(status.label)).toBeNull();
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

it("starts a process from a folded PR with no cards and opens its linked task", async () => {
  window.history.replaceState(null,"","/"); window.localStorage.clear();
  window.localStorage.setItem("codex-tg.pr-collapsed.42","true");
  vi.stubGlobal("EventSource",class {addEventListener(){} close(){}});
  const row = task("manual-result",{title:"Explain: Own changes", linked_pr_id:"42", source_key:"manual_pr:req", requests:[{id:"req",status:"starting",prompt:"Explain",created_at:""}]});
  let launched = false;
  let catalogReads = 0;
  vi.stubGlobal("fetch",vi.fn(async (url: string) => {
    const path=url.split("?")[0];
    if(path==="/v1/personal-prs")return Response.json({outgoing:{status:"current",items:[{id:"42",summary:"Own changes"}]},assigned:{status:"current",items:[]}});
    if(path==="/v1/task-cards")return Response.json(launched?[compactTask(row)]:[]);
    if(path==="/v1/pr-processes"){catalogReads++;return Response.json({processes:[{id:"p",version:1,name:"Explain"}]});}
    if(path==="/v1/personal-prs/42/run-process"){launched=true;return Response.json({task_id:row.id,existing:false});}
    if(path==="/v1/tasks/manual-result")return Response.json(row);
    return new Response(null,{status:204});
  }));
  render(<App/>);
  const actions = await screen.findByRole("button",{name:"Actions for PR #42"});
  expect(catalogReads).toBe(0);
  fireEvent.click(actions);
  expect(launched).toBe(false);
  const menu = within(await screen.findByRole("menu",{name:"Actions for PR #42"}));
  expect(menu.getByRole("menuitem",{name:"Add task"})).toBeTruthy();
  expect(menu.getByRole("menuitem",{name:"Configure processes"})).toBeTruthy();
  fireEvent.click(await menu.findByRole("menuitem",{name:"Explain"}));
  const card = await screen.findByRole("button",{name:"TASK Explain: Own changes"});
  expect(card.closest(".pr-lane")?.getAttribute("data-expanded")).toBe("true");
  expect(new URL(location.href).searchParams.get("task")).toBe(row.id);
  expect(catalogReads).toBe(1);
  await screen.findByRole("textbox",{name:"Title"});
  cleanup();window.history.replaceState(null,"","/");window.localStorage.clear();
});

it("marks the rule targets independently of the card lane, filters, and paused rules", () => {
  const pr = (id: string) => ({ id, summary: `Visible PR ${id}`, label: "Waiting for review", common_status: "waiting_for_review" });
  const release = { key: "payments:28", process: "Payments release", status: "in production" };
  const board: PersonalBoard = {
    outgoing: { status: "current", items: [pr("42"), pr("43"), pr("44")] }, assigned: { status: "current", items: [] },
    linked: [{ ...pr("45"), release }, { ...pr("46"), release: { ...release, key: "reports:99" } }],
  };
  const watch = (id: string, linked: string, column: Column, rules: CardPollingRule[], problem = "") => {
    const card = compactTask(task(id, { column, linked_pr_id: linked, polling: defaultPolling("rules") }), rules);
    return { ...card, polling: { ...card.polling!, problem } };
  };
  const cards = [
    watch("Hidden active PR watch", "42", "polling", [{ type: "pr_wait", pr_id: "+043" }]),
    watch("Hidden active release watch", "45", "polling", [{ type: "release_prod" }]),
    watch("Paused PR watch", "44", "todo", [{ type: "pr_wait", pr_id: "44" }]),
    watch("Archived release watch", "46", "done", [{ type: "release_prod" }]),
    watch("Incomplete PR watch", "44", "polling", [{ type: "pr_wait", pr_id: "44" }], "Needs configuration"),
    watch("Merge-to-Done suppressed during release watch", "45", "polling", [{ type: "pr_wait", pr_id: "44", suppressed: true }]),
  ];
  const layout = personalBoardLayout(board, new Set(["outgoing"]), cards, "visible", new Map());
  expect([...layout.polledPRs]).toEqual(["43"]);
  expect([...layout.polledReleases]).toEqual([release.key]);
  expect(layout.lanes.find(lane => lane.pr.id === "43")?.cards).toEqual([]);
  render(<>
    <PRLaneHeader section="outgoing" roles={new Set()} pr={pr("43")} polled />
    <ReleaseGroupHeader release={release} polled />
  </>);
  expect(screen.getByRole("img", { name: "PR watch active" }).closest(".pr-lane-status")).toBeTruthy();
  expect(screen.getByRole("img", { name: "Release watch active" }).closest(".release-group-heading")).toBeTruthy();
});

it("groups open PRs across sections and catches up on focus without losing card drafts", async () => {
  const rows = [
    task("development", { title: "Development", column: "todo", linked_pr_id: "42" }),
    task("review-fixes", { title: "Review fixes", card_type: "pr", arcanum_pr_id: "42", source_url: "https://a.yandex-team.ru/review/42", column: "inbox" }),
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
    if (path.split("?")[0] === "/v1/personal-prs" && listUnavailable) {
      return { ok: false, status: 503, json: async () => ({ error: "unavailable" }) };
    }
    const result = path.split("?")[0] === "/v1/personal-prs" ? lists : path === "/v1/done-archive" ? { items: rows.filter(row => row.column === "done").map(row => ({ ...row, pr_id: row.linked_pr_id })), has_archive: true } : path === "/v1/task-cards" ? rows.filter(row=>row.column!=="done").map(row => compactTask(row)) : path.endsWith("/events") ? [] : rows.find(row => path === `/v1/tasks/${row.id}`);
    return { ok: true, status: path === "/v1/board-presence" ? 204 : 200, json: async () => result };
  });
  vi.stubGlobal("fetch", fetchMock);
  render(<App />);
  await screen.findByRole("button", { name: /TASK Development/ });
  await within(screen.getByRole("region", { name: "Outgoing" })).findByText("PR list unavailable");
  listUnavailable = false;
  fireEvent.focus(window);
  await screen.findByRole("link", { name: "Open Arcanum PR #44" });
  const sectionToggle = (label: string) => screen.getByRole("button", { name: label });
  const toggle = (label: string) => {
    const control = sectionToggle(label);
    fireEvent(control, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
    fireEvent.click(control);
  };
  const headers = () => screen.queryAllByRole("link", { name: /Open Arcanum PR/ }).map(link => link.textContent);
  expect(headers()).toEqual(["#42", "#44"]);
  expect(within(screen.getByRole("region", { name: "Outgoing" })).getByText("Assigned", { selector: ".pr-lane-roles *" })).toBeTruthy();
  expect(screen.getByText("Updated implementation PR")).toBeTruthy();
  const lane42 = screen.getByRole("link", { name: "Open Arcanum PR #42" }).closest<HTMLElement>(".pr-lane")!;
  expect(within(lane42).getByRole("button", { name: /TASK Development/ })).toBeTruthy();
  expect(within(lane42).getByRole("button", { name: /PR Review fixes/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /^Done$/ }));
  const archive = within(screen.getByRole("main", { name: "Done archive" }));
  await archive.findByRole("button", { name: /Finished development/ });
  expect(archive.getByRole("button", { name: /Finished review/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Back to board" }));
  toggle("Assigned");
  expect(sectionToggle("Assigned").getAttribute("aria-expanded")).toBe("false");
  expect(sectionToggle("Outgoing").getAttribute("aria-expanded")).toBe("true");
  expect(sectionToggle("w/o PRs").getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByRole("button", { name: /TASK Legacy task/ })).toBeTruthy();
  toggle("w/o PRs");
  expect(headers()).toEqual(["#42"]);
  expect(screen.queryByRole("button", { name: /TASK Legacy task/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /PR Review fixes/ }));
  const title = await screen.findByLabelText("Title");
  expect((title as HTMLInputElement).value).toBe("Review fixes");
  fireEvent.change(title, { target: { value: "Unsaved review notes" } });
  toggle("Outgoing");
  expect(sectionToggle("Outgoing").getAttribute("aria-expanded")).toBe("false");
  expect(headers()).toEqual([]);
  toggle("w/o PRs");
  expect(new URLSearchParams(window.location.search).get("task")).toBe("review-fixes");
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Unsaved review notes");
  expect(screen.getByRole("button", { name: /TASK Legacy task/ })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /TASK Finished development/ })).toBeNull();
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
  expect(screen.queryByRole("button", { name: /PR Finished review/ })).toBeNull();
  expect(screen.getByRole("button", { name: /Review source/ })).toBeTruthy();
  lists = { ...lists, outgoing: { status: "current", items: [outbound, pr("45", "Opened during absence", "2026-01-03T10:00:00Z")] } };
  fireEvent.focus(window);
  await screen.findByRole("link", { name: "Open Arcanum PR #45" });
  expect(headers()).toEqual(["#45", "#42", "#44"]);
  lists = { ...lists, assigned: { status: "current", items: [onlyAssigned] } };
  fireEvent.focus(window);
  await waitFor(() => expect(within(screen.getByRole("region", { name: "Outgoing" })).queryByText("Assigned", { selector: ".pr-lane-roles *" })).toBeNull());
  const card = screen.getByRole("button", { name: /PR Review fixes/ });
  const dataTransfer = { setData: vi.fn(), effectAllowed: "", dropEffect: "" };
  fireEvent.dragStart(card, { dataTransfer });
  expect((sectionToggle("Outgoing") as HTMLButtonElement).disabled).toBe(true);
  const otherTodo = screen.getAllByRole("region", { name: "Active tasks" }).find(column => column.closest(".pr-lane-unlinked"))!;
  fireEvent.dragOver(otherTodo, { dataTransfer });
  fireEvent.drop(otherTodo, { dataTransfer });
  fireEvent.dragEnd(card);
  expect((sectionToggle("Outgoing") as HTMLButtonElement).disabled).toBe(false);
  const taskWrites = fetchMock.mock.calls.filter(([path, ...rest]) => String(path).startsWith("/v1/tasks") && (rest[0] as RequestInit | undefined)?.method && (rest[0] as RequestInit).method !== "GET");
  expect(taskWrites).toHaveLength(0);
});


it("reminds about each paused PR watch even when a search hides its card", () => {
  const pr = { id: "42", summary: "Payment fix", label: "Waiting for review", common_status: "waiting_for_review", lifecycle: "open" };
  const personal: PersonalBoard = { outgoing: { status: "current", items: [pr] }, assigned: { status: "current", items: [pr] } };
  const watch = (id: string, column: Column, target: string) => compactTask(task(id, {
    linked_pr_id: pr.id, column, polling: defaultPolling("rules"),
  }), [{ type: "cron" }, { type: "pr_wait", pr_id: target }]);
  const plain = compactTask(task("Visible by search", { linked_pr_id: pr.id }));
  const snapshot = (column: Column, board = personal, collapsed = ["outgoing"] as ("outgoing" | "assigned")[]) => personalBoardLayout(board, new Set(collapsed), [
    plain, watch("Read the chat", column, pr.id), watch("Other watch", "todo", "99"), watch("Active watch", "polling", pr.id),
    compactTask(task("Legacy watch", { linked_pr_id: pr.id, column, polling: defaultPolling() })),
  ], "visible", new Map());
  const layout = (column: Column, board = personal) => snapshot(column, board).lanes[0];
  expect(snapshot("inbox", personal, ["assigned", "outgoing"]).pausedSections).toEqual({ outgoing: true, assigned: true });
  expect(snapshot("inbox", personal, []).pausedSections).toEqual({ outgoing: true, assigned: false });
  expect(snapshot("polling").pausedSections).toEqual({ outgoing: false, assigned: false });
  const lane = layout("inbox");
  expect(lane.cards.map(card => card.id)).toEqual([plain.id]);
  expect([...lane.pausedWatches.keys()]).toEqual(["Read the chat", "Legacy watch"]);
  const { rerender } = render(<PRLaneHeader {...lane} section="assigned" disclosure={{ expanded: false, controls: "body", toggle: vi.fn() }} />);
  expect(screen.getByRole("img", { name: /PR watch paused/ }).closest(".pr-lane-leading")).toBeTruthy();
  expect(screen.getByText(pr.label)).toBeTruthy();
  rerender(<PRLaneHeader {...layout("polling")} section="assigned" />);
  expect(screen.queryByRole("img", { name: /PR watch paused/ })).toBeNull();
  expect(layout("todo", { ...personal, linked: [{ ...pr, lifecycle: "merged", outgoing: true }] }).pausedWatches.size).toBe(0);
  expect(layout("todo", { outgoing: { status: "current", items: [] }, assigned: { status: "current", items: [] }, linked: [pr] }).pausedWatches.size).toBe(0);
});

it("groups only by explicit PR ID independently of collapsed sections", () => {
  const header = (id: string) => ({ id, issues: ["TEAM-42"], summary: "PR", label: "Merged", common_status: "merged" });
  const board: PersonalBoard = {
    outgoing: { status: "current", items: [header("42")] },
    assigned: { status: "current", items: [] },
    linked: [{ ...header("41"), lifecycle: "merged", assigned: true }],
  };
  const cards = [
    compactTask(task("same ticket unlinked", { ticket_url: "https://st.yandex-team.ru/TEAM-42" })),
    compactTask(task("same ticket assigned", { ticket_url: "https://st.yandex-team.ru/TEAM-42", linked_pr_id: "41" })),
    compactTask(task("same ticket outgoing", { ticket_url: "https://st.yandex-team.ru/TEAM-42", linked_pr_id: "42" })),
  ];
  const layout = personalBoardLayout(board, new Set(), cards, "", new Map());
  expect(layout.laneByCard.get("same ticket assigned")).toBe("41");
  expect(layout.laneByCard.get("same ticket outgoing")).toBe("42");
  expect(layout.loose.map(card => card.id)).toEqual(["same ticket unlinked"]);
  const collapsed = personalBoardLayout(board, new Set(["outgoing", "assigned"]), cards, "", new Map());
  expect(collapsed.loose).toEqual(layout.loose);
  expect(collapsed.groups.outgoing.map(lane => lane.pr.id)).toEqual(["42"]);
  expect(collapsed.groups.assigned.map(lane => lane.pr.id)).toEqual(["41"]);
});

it("keeps Done in its PR and shows cardless PRs in an active release", () => {
  const release = { key: "release", process: "Example", status: "in production", version: "1" };
  const pr = { id: "42", summary: "PR", label: "Merged", common_status: "merged", lifecycle: "merged", outgoing: true, release };
  const board: PersonalBoard = {
    outgoing: { status: "current", items: [] },
    assigned: { status: "current", items: [] },
    linked: [pr, { ...pr, id: "43" }],
  };
  const done = compactTask(task("done", { column: "done", linked_pr_id: "42" }));
  const active = compactTask(task("active", { column: "todo", linked_pr_id: "42" }));
  const layout = personalBoardLayout(board, new Set(), [done, active], "", new Map());
  expect(layout.groups.releases.map(lane => lane.pr.id)).toEqual(["42", "43"]);
  expect(layout.loose).toEqual([]);
  expect(layout.laneByCard.get("done")).toBe("42");
  const archived = { ...board, linked: board.linked!.map(row => ({ ...row, release_inactive: true })) };
  const moved = personalBoardLayout(archived, new Set(), [done, active], "", new Map());
  expect(moved.groups.releases).toEqual([]);
  expect(moved.groups.linked[0].cards.map(card => card.id)).toEqual(["done","active"]);
  expect(personalBoardLayout(archived, new Set(), [done], "", new Map()).groups.releases[0].pr.id).toBe("42");
});

it.each(["merged", "discarded"])("confirms the full %s PR group and keeps moved cards in the explicit archive", async lifecycle => {
  const ticket = "https://st.yandex-team.ru/TEAM-42";
  let rows = [
    task("substantial", { title: "Visible work", linked_pr_id: "42", ticket_url: ticket }),
    task("hidden", { title: "Other work", linked_pr_id: "42", ticket_url: ticket }),
    task("unrelated", { title: "Different PR", linked_pr_id: "43", ticket_url: ticket }),
  ];
  const path = "/v1/personal-prs/42/move-to-done";
  window.history.replaceState(null, "", "/");
  window.localStorage.clear();
  window.localStorage.setItem("codex-tg.pr-collapsed.42", "true");
  vi.stubGlobal("EventSource", class { onopen = null; onerror = null; addEventListener() {} close() {} });
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    let value: unknown = [];
    if (url === "/v1/task-cards") value = rows.filter(row => row.column !== "done").map(row => compactTask(row));
    if (url === "/v1/done-archive") value = { items: rows.filter(row => row.column === "done").map(row => ({ ...row, pr_id: row.linked_pr_id })), has_archive: true };
    if (url.split("?")[0] === "/v1/personal-prs") value = {
      outgoing: { status: "stale", items: [] }, assigned: { status: "stale", items: [] },
      linked: [
        ...(rows.some(row => row.linked_pr_id === "42" && row.column !== "done") ?
          [{ id: "42", summary: "Closed fixture", lifecycle, label: lifecycle === "merged" ? "Merged" : "Discarded", common_status: "", outgoing: true }] : []),
        { id: "43", summary: "Open fixture", lifecycle: "open", label: "Open", common_status: "", outgoing: true },
      ],
    };
    if (url === path) {
      const group = rows.filter(row => row.linked_pr_id === "42" && row.column !== "done");
      if (init?.method === "POST") {
        expect(JSON.parse(String(init.body))).toEqual({ cards: group.map(({id, version}) => ({id, version})) });
        const moved = group.map(row => ({...row, column: "done" as const, version: row.version + 1 }));
        rows = [...rows.filter(row => !group.includes(row)), ...moved];
        value = moved.map(row => compactTask(row));
      } else {
        value = group.map(({ id, version, title, column }) => ({ id, version, title, column }));
      }
    }
    return { ok: true, status: 200, json: async () => value };
  });
  vi.stubGlobal("fetch", fetchMock);
  render(<App />);
  const link = await screen.findByRole("link", { name: "Open Arcanum PR #42" });
  expect(within(link.closest<HTMLElement>(".pr-lane")!).getByRole("button", { name: "Closed fixture" }).getAttribute("aria-expanded")).toBe("false");
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "Visible work" } });
  fireEvent.click(screen.getByRole("button", { name: "Move all to Done" }));
  const dialog = await screen.findByRole("dialog", { name: "Move PR #42 cards to Done" });
  await within(dialog).findByText("Visible work", { exact: false });
  expect(within(dialog).getByText("Other work", { exact: false })).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "Move to Done" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Move PR #42 cards to Done" })).toBeNull());
  fireEvent.change(screen.getByRole("textbox", { name: "Search tasks" }), { target: { value: "" } });
  await waitFor(() => expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: /^Done$/ }));
  const archived = within(screen.getByRole("main", { name: "Done archive" }));
  await archived.findByRole("button", { name: /Visible work.*PR #42/ });
  expect(archived.getByRole("button", { name: /Other work.*PR #42/ })).toBeTruthy();
  expect(archived.queryByRole("link", { name: /Open Arcanum PR/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Back to board" }));
  expect(screen.queryByRole("link", { name: "Open Arcanum PR #42" })).toBeNull();
  expect(rows.find(row => row.id === "unrelated")?.column).toBe("todo");
  expect(window.localStorage.getItem("codex-tg.pr-collapsed.42")).toBeNull();
  expect(fetchMock.mock.calls.filter(([url]) => url === "/v1/done-archive")).toHaveLength(1);
});
