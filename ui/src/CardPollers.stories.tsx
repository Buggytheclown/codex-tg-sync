import type { Meta, StoryObj } from "@storybook/react-vite";
import { CardPollers } from "./CardPollers";
import { exampleCard, examplePR } from "./storybook/boardFixture";

const polling = exampleCard(examplePR()).polling!;
const meta = {
  title: "Polling/Card pollers",
  component: CardPollers,
  tags: ["autodocs"],
  decorators: [Story => <div className="card-with-link" style={{ maxWidth: "var(--story-card-width)" }}>
    <div className="task-card"><Story /></div>
  </div>],
  parameters: { docs: { description: { component: "Show the compact poller summary inside an actual card container. Use the Polling tab for configuration. See `ui/src/CardPollers.tsx`." } } },
} satisfies Meta<typeof CardPollers>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Active rules explain what the task is waiting for. */
export const Active: Story = { args: { polling, column: "polling" } };

/** Keep configured rules visible when the card leaves Polling. */
export const Paused: Story = { args: { polling, column: "todo" } };

/** The failed check treatment still shows the configured rules. */
export const CheckFailed: Story = {
  args: { polling: { ...polling, last_error: "The demo check timed out." }, column: "polling" },
};
