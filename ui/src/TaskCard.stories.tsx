import { useState } from "react";
import { expect, fn, waitFor } from "storybook/test";
import { CardSample } from "./storybook/CardSample";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { TaskCard } from "./App";
import { exampleCard, examplePR, exampleSchedule, exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Rows/Task row",
  component: TaskCard,
  tags: ["autodocs"],
  args: { task: exampleCard(exampleTask()), selected: false, onSelect: () => {} },
  render: ({ task, saving, selected }) => <CardSample key={task.title} initial={task} saving={saving} selected={selected} />,
  parameters: { docs: { description: { component: "Production task rows with chat, priority, status, poller, ticket and title. Change the viewport to inspect wrapping." } } },
} satisfies Meta<typeof TaskCard>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Use an ordinary task for work that belongs to a card independent of its external references. */
export const TaskExample: Story = {
  args: { task: exampleCard(exampleTask({ description: "Summarize changes and confirm test coverage." })) },
};

/** A PR card can show waiting rules and a linked chat while the PR lane owns its status badge. */
export const PullRequest: Story = { args: { task: exampleCard(examplePR()), selected: true } };

/** A Schedule card uses the same controls and shows its scheduled poller. */
export const Schedule: Story = { args: { task: exampleCard(exampleSchedule()) } };

const longTitleCard = exampleCard(examplePR());

/** Compare the same title, priority and polling rules by resizing the viewport. */
export const LongTitle: Story = {
  args: { task: {
    ...longTitleCard,
    title: "Confirm that temporary payment failures with a long upstream description can be retried safely",
    polling: { ...longTitleCard.polling!, rules: [
      { type: "pr_wait", condition_groups: [["request_changes"]] },
      { type: "pr_wait", condition_groups: [["pr_merged"]] },
    ] },
  } },

};

/** The saving state reserves position feedback inside the existing card. */
export const SavingPosition: Story = { args: { task: exampleCard(examplePR()), saving: true } };

function ApprovalRows({ onSelect, onApprove }: {
  onSelect: () => void;
  onApprove: (id: string) => Promise<void>;
}) {
  const [submitted, setSubmitted] = useState(false);
  const task = exampleCard(exampleTask({ title: "Check reconciliation after a partial payment retry" }));
  return <div style={{ maxWidth: 560 }}>
    <CardSample initial={task} />
    <TaskCard task={{ ...task, id: "approval", requests: [{
      id: "approval", status: submitted ? "starting" : "pending_approval", can_approve: !submitted,
    }] }} selected={false} onMove={() => {}} onSelect={onSelect} onApprove={async id => {
      await onApprove(id);
      setSubmitted(true);
    }} />
  </div>;
}

/** Place the launch action beside the title, using the same row and button sizes as the board. */
export const AwaitingApproval: Story = {
  args: { onSelect: fn(), onApprove: fn(() => new Promise<void>(resolve => setTimeout(resolve, 750))) },
  render: ({ onSelect, onApprove }) => <ApprovalRows onSelect={onSelect} onApprove={onApprove!} />,
};

/** Exercise the keyboard action and its in-flight state. */
export const ApproveLaunch: Story = {
  ...AwaitingApproval,
  args: { ...AwaitingApproval.args, onSelect: fn(), onApprove: fn(() => new Promise<void>(resolve => setTimeout(resolve, 750))) },
  play: async ({ canvas, canvasElement, userEvent, args }) => {
    await document.fonts.ready;
    const [regular, approval] = Array.from(canvasElement.querySelectorAll(".board-row"));
    await expect(approval.getBoundingClientRect().height).toBe(regular.getBoundingClientRect().height);
    const button = canvas.getByRole("button", { name: "Approve" });
    await expect(button.closest(".task-card")).toBeNull();
    await expect(approval.querySelector("[draggable=true]")).toBeTruthy();
    button.focus();
    await userEvent.keyboard("{Enter}");
    await expect(canvas.getByRole("button", { name: "Approving…" })).toBeDisabled();
    await expect(args.onSelect).not.toHaveBeenCalled();
    await expect(args.onApprove).toHaveBeenCalledTimes(1);
    await expect(args.onApprove).toHaveBeenCalledWith("approval");
    await waitFor(() => expect(canvas.getByText("Starting Codex…")).toBeVisible());
  },
};

/** Launch feedback shares the title cell on narrow rows. */
export const LaunchFeedback: Story = {
  render: ({ task }) => <div style={{ maxWidth: 560 }}>
    {["session_started", "starting", "failed", "outcome_unknown"].map(status =>
      <CardSample key={status} initial={{
        ...task, id: status, title: "Verify the payment retry and upstream processing",
        source_key: "manual_pr:demo", requests: [{ id: "demo", status }],
      }} />)}
  </div>,
  play: async ({ canvasElement }) => {
    await document.fonts.ready;
    const rows = Array.from(canvasElement.querySelectorAll(".board-row"));
    await expect(rows).toHaveLength(4);
    const [first, ...others] = rows.map(row => row.getBoundingClientRect().height);
    for (const height of others) await expect(height).toBe(first);
  },
};
