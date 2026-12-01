import { Label } from "@gravity-ui/uikit";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { expect, fn, screen, within } from "storybook/test";
import { CompactPoller, PollingDot } from "./CardPollers";
import type { PollingSummary } from "./model";
import { PRActionMenu } from "./PRActionMenu";
import type { PRProcess } from "./PRProcessDialog";

const processes: PRProcess[] = [
  { id: "review", version: 1, name: "PR review", kind: "review", chat_name: "Review #{{pr_id}}", prompt: "Review {{pr_url}}" },
  { id: "summary", version: 1, name: "Summarize changes", kind: "custom", chat_name: "Summary #{{pr_id}}", prompt: "Summarize {{pr_url}}" },
];

const meta = { title: "Elements/PR actions and polling", component: PRActionMenu, tags: ["!autodocs"] } satisfies Meta<typeof PRActionMenu>;
export default meta;
type Story = StoryObj<typeof meta>;

export const Actions: Story = {
  args: { pr: "9101", loadProcesses: async () => ({ processes }), onRun: fn(), onConfigure: fn(), onAddTask: fn() },
  render: args => <div className="pr-lane-heading">
    <div className="pr-lane-leading"><span className="pr-lane-id">#9101</span><PRActionMenu {...args} /></div>
    <div className="pr-lane-title"><strong>Check payment retries</strong></div>
    <div className="pr-lane-status"><PollingDot label="PR watch active" /><Label size="xs" theme="info">In review</Label></div>
  </div>,
  play: async ({ canvas, userEvent }) => {
    const trigger = canvas.getByRole("button", { name: "Actions for PR #9101" });
    await userEvent.click(trigger);
    const menu = within(await screen.findByRole("menu", { name: "Actions for PR #9101" }));
    const review = await menu.findByRole("menuitem", { name: "PR review" });
    await expect(review).toBeVisible();
    await expect(review.getBoundingClientRect().height).toBeGreaterThanOrEqual(36);
    await expect(menu.getByRole("menuitem", { name: "Add task" })).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: "Configure processes" })).toBeVisible();
  },
};

const releasePoller: PollingSummary = {
  type: "release_prod", mode: "once", action: { type: "return_task" }, problem: "",
};

export const ActiveRelease: Story = {
  args: Actions.args,
  render: () => <div>
    <header className="release-group-heading">
      <h3>Payments release #28</h3>
      <span className="release-monitor"><PollingDot label="Release watch active" /><Label size="2xs" theme="utility">Assembling release</Label></span>
    </header>
    <div className="form-actions">
      <CompactPoller polling={releasePoller} column="polling" />
      <CompactPoller polling={{ ...releasePoller, type: "pr_wait" }} column="polling" />
      <CompactPoller polling={releasePoller} column="inbox" />
    </div>
  </div>,
};
