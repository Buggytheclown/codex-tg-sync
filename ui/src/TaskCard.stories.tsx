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
