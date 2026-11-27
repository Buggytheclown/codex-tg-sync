import type { Meta, StoryObj } from "@storybook/react-vite";
import { expect, screen } from "storybook/test";
import { BoardBrand } from "./BoardBrand";

const meta = {
  title: "Elements/Board sync",
  component: BoardBrand,
  render: args => <header className="app-header" style={{ minHeight: 68 }}><BoardBrand {...args} /></header>,
} satisfies Meta<typeof BoardBrand>;
export default meta;
type Story = StoryObj<typeof meta>;

export const Connected: Story = { args: { connected: true } };

export const NeedsAttention: Story = {
  args: { connected: true, issues: ["Assigned PR list is unavailable.", "PR auto-linking paused while the personal PR lists are incomplete."] },
  play: async ({ args, canvas, userEvent }) => {
    const status = canvas.getByRole("img", { name: "Board sync needs attention" });
    await userEvent.hover(status);
    const tooltip = await screen.findByRole("tooltip");
    for (const issue of args.issues ?? []) await expect(tooltip).toHaveTextContent(issue);
  },
};
