import { useRef, useState } from "react";
import type { ComponentProps } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { http, HttpResponse } from "msw";
import { expect, within } from "storybook/test";
import { TaskInspector } from "./App";
import { arcanumReviewLink, taskSourceKind } from "./model";
import type { Task, TaskEvent } from "./model";
import { exampleTask, exampleWaiting } from "./storybook/boardFixture";
import { loadMockNetwork } from "./storybook/mockNetwork";

type InspectorProps = ComponentProps<typeof TaskInspector>;
const sample = exampleTask({
  id: "storybook-inspector-task",
  title: "Verify reconciliation after a duplicate payment retry",
  description: "Compare the captured amount and the settlement ledger after sending the same retry twice.",
  column: "polling",
  priority: "high",
  linked_pr_id: "9101",
  source_key: "arcanum_changes:9101",
  thread_id: "storybook-inspector-thread",
  execution: { last_seen_turn_status: "completed" },
  polling: exampleWaiting(),
  requests: [
    { id: "demo-request-completed", status: "session_completed", prompt: "Check the settlement ledger after the retry.", created_at: "2026-01-15T10:08:00Z" },
    { id: "demo-request-failed", status: "session_failed", prompt: "Continue the reconciliation check in the same chat.",
      target_thread_id: "storybook-inspector-thread", error_summary: "The demo chat disconnected before the check finished.", created_at: "2026-01-15T10:02:00Z" },
  ],
});
const events: TaskEvent[] = [
  ["created", "2026-01-15T09:00:00Z"],
  ["moved", "2026-01-15T10:04:00Z"],
  ["polling_event", "2026-01-15T10:08:00Z"],
].map(([kind, created_at]) => ({
  id: kind, task_id: sample.id, kind, event_key: kind, created_at, result_task_id: "", payload: {},
}));
events.push(
  { ...events[0], id: "rename", kind: "edited", created_at: "2026-01-15T10:09:00Z", payload: { changes: [
    { path: ["title"], before: "Verify reconciliation", after: sample.title },
    { path: ["priority"], before: "normal", after: "high" },
  ] } },
  { ...events[0], id: "settings", kind: "polling_configured", created_at: "2026-01-15T10:10:00Z", payload: { changes: [
    { path: ["polling", "config", "rules", "Rule 1 · Production check", "config", "delay_minutes"], before: 5, after: 15 },
  ] } },
  { ...events[0], id: "clear", kind: "edited", created_at: "2026-01-15T10:11:00Z", payload: { changes: [
    { path: ["description"], before: "Verify the retry in production.\nCompare both ledger entries.", after: "" },
  ] } },
);

type SaveInput = Partial<Pick<Task, "title" | "description" | "priority" | "source_url" | "config" | "polling">> & {
  expected_version: number;
};

function InspectorExample({ initialTab = "overview", failOnce = false, approval = false, waitingForInput = false, signal }: {
  initialTab?: InspectorProps["tab"];
  failOnce?: boolean;
  approval?: boolean;
  waitingForInput?: boolean;
  signal: AbortSignal;
}) {
  const [tab, setTab] = useState(initialTab);
  const [task, setTask] = useState<Task>(() => approval ? { ...sample, requests: [{
    id: "demo-approval", status: "pending_approval", can_approve: true,
    prompt: "Check the settlement ledger after the retry.", target_thread_id: sample.thread_id,
    created_at: "2026-01-15T10:12:00Z",
  }] } : waitingForInput ? {
    ...sample, execution: { last_seen_thread_status: "active[waitingOnUserInput]", last_seen_turn_status: "inProgress" },
  } : sample);
  const current = useRef(task);
  const failNext = useRef(failOnce);
  const drafts = useRef<InspectorProps["drafts"]>(new Map());
  function update(changes: Partial<Task>, version: number) {
    if (signal.aborted) throw new Error("The example was closed.");
    if (version !== current.current.version) throw new Error("The example task changed. Reload latest settings.");
    const next = { ...current.current, ...changes, version: version + 1, updated_at: new Date().toISOString() };
    current.current = next;
    setTask(next);
    return next;
  }
  async function save(input: unknown) {
    const { expected_version, ...changes } = input as SaveInput;
    return update(changes, expected_version);
  }
  return <aside className="detail-panel" aria-label="Task details and settings" style={{ maxWidth: "var(--inspector-width)" }}>
    <TaskInspector task={task} busy={false} drafts={drafts.current} tab={tab} sourceKind={taskSourceKind(task)}
      onTabChange={setTab} onFailure={() => {}}
      onSaveOverview={async input => {
        await new Promise(resolve => setTimeout(resolve, 700));
        if (failNext.current) {
          failNext.current = false;
          throw new Error("Demo save failed. Your draft is still here.");
        }
        return save(input);
      }}
      onSavePolling={save} onMove={column => { update({ column }, current.current.version); }}
      onApprove={async id => {
        await new Promise(resolve => setTimeout(resolve, 750));
        update({ requests: current.current.requests.map(request => request.id === id
          ? { ...request, status: "starting", can_approve: false }
          : request) }, current.current.version);
      }}
      onSavePR={async (url, version) => update({ linked_pr_id: arcanumReviewLink(url)?.id || "" }, version)}
      onActivate={async saved => update({ column: "polling" }, saved.version)}
      onLink={async (thread_id, version) => update({ thread_id }, version)} />
  </aside>;
}

const meta = {
  title: "Details/Task inspector",
  tags: ["!autodocs"],
  loaders: [loadMockNetwork],
  beforeEach: ({ loaded }) => loaded.releaseNetwork,
  parameters: { msw: { handlers: [
    http.get(`/v1/tasks/${sample.id}/events`, () => HttpResponse.json(events)),
  ] } },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

/** The real inspector on its own. Switch between tabs and edit the title to see autosave. See ui/src/App.tsx. */
export const Overview: Story = { render: (_args, { abortSignal }) => <InspectorExample signal={abortSignal} /> };

/** Open the saved prompt and target chat before approving a continuation. */
export const AwaitingApproval: Story = { render: (_args, { abortSignal }) => <InspectorExample approval signal={abortSignal} /> };

export const CodexWaitingForInput: Story = {
  render: (_args, { abortSignal }) => <InspectorExample waitingForInput signal={abortSignal} />,
  play: async ({ canvas }) => {
    await expect(canvas.getByText("Waiting for input")).toBeVisible();
    await expect(canvas.getByRole("link", { name: /open in codex/i })).toHaveAttribute("href", "codex://threads/storybook-inspector-thread");
  },
};

/** Retry the failed autosave to keep the edited title. */
export const RetrySave: Story = {
  render: (_args, { abortSignal }) => <InspectorExample failOnce signal={abortSignal} />,
  play: async ({ canvas, userEvent }) => {
    const title = canvas.getByRole("textbox", { name: "Title" });
    await userEvent.clear(title);
    await userEvent.type(title, "Verify the updated settlement");
    await userEvent.tab();
    await canvas.findByRole("button", { name: "Retry overview save" }, { timeout: 5000 });
  },
};

/** Review and edit a configured Polling workflow. */
export const Polling: Story = { render: (_args, { abortSignal }) => <InspectorExample initialTab="polling" signal={abortSignal} /> };

/** Compare short values and read the full previous description directly in the timeline. */
export const History: Story = {
  render: (_args, { abortSignal }) => <InspectorExample initialTab="history" signal={abortSignal} />,
  play: async ({ canvas }) => {
    await expect(await canvas.findByText("Verify the retry in production. Compare both ledger entries.")).toBeVisible();
    await expect(canvas.getByText("Empty", { exact: true })).toBeVisible();
    await expect(canvas.getByText("15", { exact: true })).toBeVisible();
    await expect(canvas.getByText("Polling › Rule 1 · Production check")).toBeVisible();
    await expect(canvas.getByText("Normal", { exact: true })).toBeVisible();
    const comparison = canvas.getByText("Verify reconciliation", { exact: true }).closest(".history-values")!;
    const [before, after] = Array.from(comparison.children, value => value.getBoundingClientRect());
    await expect(within(comparison as HTMLElement).getByText("Before", { exact: true })).toBeVisible();
    await expect(within(comparison as HTMLElement).getByText("After", { exact: true })).toBeVisible();
    if (comparison.closest(".history-event")!.clientWidth <= 300) {
      await expect(after.top).toBeGreaterThan(before.bottom);
    }
  },
};
