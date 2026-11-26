import { CardSample } from "./storybook/CardSample";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { CompactPoller } from "./CardPollers";
import { exampleCard, examplePR } from "./storybook/boardFixture";

const polling = exampleCard(examplePR()).polling!;
const meta = {
  title: "Polling/Row poller",
  component: CompactPoller,
  tags: ["autodocs"],
  render: args => <CardSample key={JSON.stringify(args)} initial={{ ...exampleCard(examplePR()), ...args }} />,
} satisfies Meta<typeof CompactPoller>;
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
