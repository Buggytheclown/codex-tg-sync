import { CardSample } from "./storybook/CardSample";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { TaskCard } from "./App";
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

/** Use an ordinary task for work that belongs to a card independent of its external references. */
export const TaskExample: Story = {
  args: { task: exampleCard(exampleTask({ description: "Summarize changes and confirm test coverage." })) },
};

/** A PR card can show waiting rules and a linked chat while the PR lane owns its status badge. */
export const PullRequest: Story = { args: { task: exampleCard(examplePR()), selected: true } };

/** A Schedule card uses the same controls and shows its scheduled poller. */
export const Schedule: Story = { args: { task: exampleCard(exampleSchedule()) } };

const longTitleCard = exampleCard(examplePR());

/** Compare the same title, priority and polling rules at narrow and typical desktop column widths. */
export const LongTitle: Story = {
  args: { task: {
    ...longTitleCard,
    title: "Confirm that temporary payment failures with a long upstream description can be retried safely",
    polling: { ...longTitleCard.polling!, rules: [
      { type: "pr_wait", condition_groups: [["request_changes"]] },
      { type: "pr_wait", condition_groups: [["pr_merged"]] },
    ] },
  } },
  render: ({ task }) => <div className="story-card-widths">
    <section className="story-card-narrow"><h3>Narrow column</h3><CardSample initial={task} /></section>
    <section><h3>Typical column</h3><CardSample initial={task} /></section>
  </div>,
};

/** The saving state reserves position feedback inside the existing card. */
export const SavingPosition: Story = { args: { task: exampleCard(examplePR()), saving: true } };
