import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { TaskCard } from "./App";
import { emptyConfig, taskSourceKind } from "./model";
import type { TaskCard as Card } from "./model";
import { exampleCard, examplePR, exampleSchedule, exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Cards/Task card",
  component: TaskCard,
  tags: ["autodocs"],
  args: { task: exampleCard(exampleTask()), selected: false, onSelect: () => {} },
  render: ({ task, saving, selected }) => <CardSample key={task.title} initial={task} saving={saving} selected={selected} />,
  parameters: { docs: { description: { component: [
    "Use the same card layout for Task, PR and Schedule. See `ui/src/App.tsx`.",
    "See [heading](?path=/story/cards-card-parts--heading), [priority](?path=/story/cards-card-parts--priority), [footer](?path=/story/cards-card-parts--footer-overview) and [pollers](?path=/story/polling-card-pollers--active) separately.",
  ].join(" ") } } },
} satisfies Meta<typeof TaskCard>;
export default meta;
type Story = StoryObj<typeof meta>;

function CardSample({ initial, saving = false, selected = false }: { initial: Card; saving?: boolean; selected?: boolean }) {
  const [task, setTask] = useState(initial);
  const [active, setActive] = useState(selected);
  return <div style={{ width: 300, maxWidth: "100%" }}>
    <TaskCard task={task} selected={active} saving={saving} controlsDisabled={saving}
      sourceKind={taskSourceKind(task)}
      onSelect={() => setActive(!active)} onPriority={async priority => setTask(current => ({ ...current, priority }))}
      onTicket={async (ticket_url, version) => {
        const updated = { ...task, ticket_url, version: version + 1 };
        setTask(updated);
        return updated;
      }}
      onLink={async (thread_id, version) => {
        const updated = { ...task, thread_id, version: version + 1 };
        setTask(updated);
        return { ...updated, config: emptyConfig(), polling: undefined, requests: [] };
      }} />
  </div>;
}

/** Use an ordinary task for work that belongs to a card independent of its external references. */
export const TaskExample: Story = {
  args: { task: exampleCard(exampleTask({ description: "Summarize changes and confirm test coverage." })) },
};

/** A PR card can show waiting rules and a linked chat while the PR lane owns its status badge. */
export const PullRequest: Story = { args: { task: exampleCard(examplePR()), selected: true } };

/** A Schedule card uses the same controls and shows its scheduled poller. */
export const Schedule: Story = { args: { task: exampleCard(exampleSchedule()) } };

/** Verify that long task names wrap within the same card footprint. */
export const LongTitle: Story = {
  args: { task: exampleCard(exampleTask({ title: "Confirm that temporary payment failures with a long upstream description can be retried safely" })) },
};

/** The saving state reserves position feedback inside the existing card. */
export const SavingPosition: Story = { args: { task: exampleCard(examplePR()), saving: true } };
