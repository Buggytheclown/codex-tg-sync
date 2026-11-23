import { useRef, useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { PRControl } from "./PRControl";
import { arcanumReviewLink } from "./model";
import { exampleTask } from "./storybook/boardFixture";

const meta = {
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
  return <div className="panel-body" style={{ width: 480, maxWidth: "100%" }}>
    <div className="pr-connection">
      <PRControl task={task} busy={false} onSave={async (url, version) => {
        if (rejectNext.current) {
          rejectNext.current = false;
          throw new Error("The demo PR link could not be saved. Try again.");
        }
        const next = { ...task, linked_pr_id: arcanumReviewLink(url)?.id || "", version: version + 1 };
        setTask(next);
        return next;
      }} />
    </div>
  </div>;
}

/** Attach a PR to a Task using its number or an Arcanum review URL. */
export const Empty: Story = { args: { task: exampleTask(), busy: false }, render: () => <PRLinkExample /> };

/** Edit the PR number or clear the input to unlink it. */
export const Linked: Story = { args: Empty.args, render: () => <PRLinkExample linked /> };

/** Try a malformed link for validation, or a valid link for a simulated first-save failure and retry. */
export const SaveError: Story = { args: Empty.args, render: () => <PRLinkExample linked failOnce /> };
