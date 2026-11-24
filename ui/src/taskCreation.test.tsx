// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
} from "@testing-library/react";
import { render } from "./testRender";
import { TaskChatDialog } from "./forms";
import { NewTask, TaskCard } from "./App";
import { FixChatName } from "./CreateChat";
import { compactTask, emptyConfig, type Task } from "./model";
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const task: Task = {
  id: "task",
  thread_id: "",
  source_url: "",
  source_key: "",
  card_type: "task",
  title: "Project Title",
  ticket_url: "https://st.yandex-team.ru/TASK-42",
  column: "todo",
  position: 1,
  version: 1,
  description: "",
  config: emptyConfig(),
  requests: [],
  created_at: "",
  updated_at: "",
};
it("keeps a manually edited title when Tracker finishes later", async () => {
  let resolve!: (r: unknown) => void;
  vi.stubGlobal(
    "fetch",
    vi.fn(() => new Promise((r) => (resolve = r))),
  );
  const save = vi.fn().mockResolvedValue(undefined);
  render(<NewTask busy={false} onSave={save} />);
  fireEvent.change(screen.getByLabelText("Tracker ticket"), {
    target: { value: "TASK-42" },
  });
  fireEvent.blur(screen.getByLabelText("Tracker ticket"));
  fireEvent.change(screen.getByLabelText("Title"), {
    target: { value: "My title" },
  });
  resolve({
    ok: true,
    json: async () => ({ summary: "Tracker title", url: task.ticket_url }),
  });
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe(
    "My title",
  );
  fireEvent.click(screen.getByRole("button", { name: "Create task" }));
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith(
      expect.objectContaining({ title: "My title", ticket_url: "TASK-42" }),
    ),
  );
});
it("autofills an empty title", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue({
        ok: true,
        json: async () => ({ summary: "Project title", url: task.ticket_url }),
      }),
  );
  render(<NewTask busy={false} onSave={vi.fn()} />);
  fireEvent.change(screen.getByLabelText("Tracker ticket"), {
    target: { value: "TASK-42" },
  });
  fireEvent.blur(screen.getByLabelText("Tracker ticket"));
  await waitFor(() =>
    expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe(
      "Project title",
    ),
  );
});
it("starts with the brief and creates a manual task with default launch settings", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  render(<NewTask busy={false} onSave={save} />);
  expect(screen.getAllByRole("textbox").map(input => input.id)).toEqual(
    ["Title", "Description", "Tracker ticket"].map(label => screen.getByLabelText(label).id),
  );
  expect(screen.queryByText(/initial prompt|continuation prompt|execution settings|something to work on/i)).toBeNull();
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Plan QA" } });
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "Check the form." } });
  fireEvent.click(screen.getByRole("button", { name: "Create task" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith({
    title: "Plan QA", description: "Check the form.", column: "todo", priority: "normal",
    card_type: "task", ticket_url: "", source_url: "", config: emptyConfig(),
  }));
});

it("uses a ticket title over a manual one only on explicit request", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, json: async () => ({ summary: "From Tracker" }) }));
  render(<NewTask busy={false} onSave={vi.fn()} />);
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Manual" } });
  const ticket = screen.getByLabelText("Tracker ticket");
  fireEvent.change(ticket, { target: { value: "TASK-42" } });
  fireEvent.keyDown(ticket, { key: "Enter" });
  fireEvent.blur(ticket);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Use ticket title" }));
  expect(await screen.findByDisplayValue("From Tracker")).toBeTruthy();
});

it("ignores a late ticket lookup after switching to PR and saves only the PR link", async () => {
  let finish!: (response: unknown) => void;
  vi.stubGlobal("fetch", vi.fn(() => new Promise(resolve => { finish = resolve; })));
  const save = vi.fn().mockResolvedValue(undefined);
  render(<NewTask busy={false} onSave={save} />);
  const ticket = screen.getByLabelText("Tracker ticket");
  fireEvent.change(ticket, { target: { value: "TASK-42" } });
  fireEvent.blur(ticket);
  fireEvent.click(screen.getByRole("combobox", { name: "Card type" }));
  fireEvent.click(screen.getByRole("option", { name: "PR" }));
  await act(async () => finish({ ok: true, json: async () => ({ summary: "Old ticket" }) }));
  fireEvent.change(screen.getByLabelText("Arcanum PR"), { target: { value: "42" } });
  expect(screen.queryByLabelText("Tracker ticket")).toBeNull();
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("");
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Review PR" } });
  fireEvent.click(screen.getByRole("button", { name: "Create task" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({
    card_type: "pr", title: "Review PR", ticket_url: "", source_url: "42",
  })));
});

it("opens a recovered chat with a plain URL", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValue({
        ok: true,
        json: async () => ({ state: "ready", thread_id: "chat", fresh: false }),
      }),
  );
  render(<TaskChatDialog task={task} busy={false} onLink={vi.fn()} onClose={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Create chat" }));
  expect(
    (await screen.findByRole("link", { name: "Open in Codex" })).getAttribute(
      "href",
    ),
  ).toBe("codex://threads/chat");
});
it("refreshes a naming proposal on a new PR card version", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce({ ok: true, json: async () => ({}) })
    .mockResolvedValue({
      ok: true,
      json: async () => ({ name: "Фикс TASK-42 Project Title" }),
    });
  vi.stubGlobal("fetch", fetcher);
  const pr = {
    ...task,
    card_type: "pr" as const,
    thread_id: "chat",
  };
  const view = render(<FixChatName task={pr} />);
  await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
  view.rerender(<FixChatName task={{ ...pr, version: pr.version + 1 }} />);
  expect(
    await screen.findByRole("button", { name: "Apply template" }),
  ).toBeTruthy();
});

it("shows both chat actions only after opening the empty Codex icon", () => {
  render(<TaskCard task={compactTask(task)} selected={false} onSelect={vi.fn()} onDragStart={vi.fn()} onLink={vi.fn()} />);
  expect(screen.queryByRole("button", { name: "Create chat" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Link Codex: no chat linked" }));
  expect(screen.getByLabelText("Chat ID or link")).toBeTruthy();
  const actions = Array.from(screen.getByRole("dialog").querySelectorAll("form button"));
  expect(actions.map(button => button.textContent)).toEqual(["Cancel", "Create chat", "Link chat"]);

  expect((screen.getByRole("button", { name: "Link chat" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "Create chat" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("button", { name: "Create chat" })).toBeNull();
});

it("creates from the link form with empty input and blocks conflicting actions", async () => {
  let finish!: (value: unknown) => void;
  const fetcher = vi.fn(() => new Promise(resolve => { finish = resolve; }));
  vi.stubGlobal("fetch", fetcher);
  const link = vi.fn();
  render(<TaskChatDialog task={task} busy={false} onLink={link} onClose={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Create chat" }));
  expect(fetcher).toHaveBeenCalledTimes(1);
  expect((screen.getByRole("button", { name: "Link chat" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "Cancel" }) as HTMLButtonElement).disabled).toBe(true);
  finish({ ok: true, json: async () => ({ state: "ready", thread_id: "new-chat", fresh: false }) });
  expect(await screen.findByRole("link", { name: "Open in Codex" })).toBeTruthy();
  expect(link).not.toHaveBeenCalled();
});

it("keeps existing chat replacement as a link-only operation", () => {
  render(<TaskChatDialog task={{...task, thread_id:"existing"}} busy={false} onLink={vi.fn()} onClose={vi.fn()} />);
  expect(screen.queryByRole("button", { name: "Create chat" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Copy ticket URL" })).toBeNull();
});

it("selects a recent chat on demand and creates the card with its brief in one save", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, json: async () => ({
    data: [{ id: "chat-id", name: "Review invoices" }],
  }) }));
  const save = vi.fn().mockResolvedValue(undefined);
  render(<NewTask busy={false} onSave={save} />);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText("Description"), { target: { value: "My notes" } });
  fireEvent.click(screen.getByRole("combobox", { name: "Codex chat" }));
  fireEvent.click(await screen.findByRole("option", { name: "Review invoices" }));
  fireEvent.click(screen.getByRole("button", { name: "Create task" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({
    title: "Review invoices", description: "My notes", thread_id: "chat-id", column: "todo",
  })));
});
