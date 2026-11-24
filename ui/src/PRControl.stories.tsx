import { screen, within } from "storybook/test";
import { withInspectorBody } from "./storybook/inspectorBody";
import { useRef, useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { PRControl } from "./PRControl";
import { arcanumReviewLink } from "./model";
import { exampleTask } from "./storybook/boardFixture";

const meta = {
  decorators: [withInspectorBody],
  title: "Details/PR link",
  component: PRControl,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "Use the PR editor from `ui/src/PRControl.tsx` in Overview. Empty input removes the PR link from an ordinary Task." } } },
} satisfies Meta<typeof PRControl>;
export default meta;
type Story = StoryObj<typeof meta>;

function PRLinkExample({ linked = false, failOnce = false }: { linked?: boolean; failOnce?: boolean }) {
  const [task, setTask] = useState(() => exampleTask({ linked_pr_id: linked ? "9101" : "" }));
  const rejectNext = useRef(failOnce);
  return <div className="pr-connection">
    <PRControl task={task} busy={false} onSave={async (url, version) => {
      if (rejectNext.current) {
        rejectNext.current = false;
        throw new Error("The demo PR link could not be saved. Try again.");
      }
      const next = { ...task, linked_pr_id: arcanumReviewLink(url)?.id || "", version: version + 1 };
      setTask(next);
      return next;
    }} />
  </div>;
}

/** Attach a PR to a Task using its number or an Arcanum review URL. */
export const Empty: Story = { args: { task: exampleTask(), busy: false }, render: () => <PRLinkExample />,
  play: async ({ canvas, userEvent }) => {
    await userEvent.click(canvas.getByRole("button", { name: "Add PR" }));
    await screen.findByRole("dialog", { name: "Add PR" });
  },
};

/** Edit the PR number or clear the input to unlink it. */
export const Linked: Story = { args: Empty.args, render: () => <PRLinkExample linked /> };

/** The first save failed. Inspect the retained ID and save again to recover. */
export const SaveError: Story = {
  args: Empty.args,
  render: () => <PRLinkExample linked failOnce />,
  parameters: { docs: { description: { story: "Open the [PR link save error](?path=/story/details-pr-link--save-error) to inspect the retained draft and retry. Edit the link and save to exercise the failure." } } },
  play: async ({ canvas, userEvent }) => {
    canvas.getByRole("button", { name: "Edit PR" }).focus({ preventScroll: true });
    await userEvent.keyboard("{Enter}");
    const dialog = within(await screen.findByRole("dialog"));
    const field = dialog.getByRole("textbox", { name: "PR ID or URL" });
    await userEvent.clear(field);
    await userEvent.type(field, "9102");
    await userEvent.click(dialog.getByRole("button", { name: "Save PR" }));
    await dialog.findByRole("alert");
  },
};
