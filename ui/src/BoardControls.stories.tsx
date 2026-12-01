import { withInspectorBody } from "./storybook/inspectorBody";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { Button, Checkbox as GravityCheckbox, Disclosure, Link } from "@gravity-ui/uikit";
import { BoardInput } from "./controls";
import { WorkingDirectoryField } from "./forms";
import { useState } from "react";

const meta = {
  title: "Elements/Board controls",
  tags: ["autodocs"],
  parameters: {
    docs: { description: { component: "Use these Gravity UI controls with the shared board theme. See the [task inspector](?path=/story/details-task-inspector--overview) for tabs and the [task board](?path=/story/board-task-board--with-details) for header controls in context." } },
  },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

/** Use the action view for the main form action, normal for its companion and flat for inline actions. */
export const FormActions: Story = {
  render: () => <div style={{ display: "grid", gap: "var(--space-12)", justifyItems: "start" }}>
    <div className="form-actions" style={{ margin: 0 }}>
      <Button view="action">Save settings</Button>
      <Button>Cancel</Button>
    </div>
    <Button view="flat">+ AND</Button>
    <Button view="flat" aria-label="Close editor">×</Button>
    <Button view="action" disabled>Saving…</Button>
  </div>,
};

/** Use a regular link for navigation. See the task row and PR heading for links to external services. */
export const Links: Story = {
  render: () => <Link href="#example-source">Open source ↗</Link>,
};

/** Keep the search with board-wide actions in the header. See ui/src/App.tsx. */
export const Search: Story = {
  render: () => <div className="header-board-tools"><BoardInput className="search" hasClear
    aria-label="Search tasks" placeholder="Find a task…" /></div>,
};

/** Use a checkbox for an independent setting saved together with a form. */
export const Checkbox: Story = {
  render: () => <GravityCheckbox defaultChecked>Source enabled</GravityCheckbox>,
};

function ExecutionDirectoryExample() {
  const [cwd, setCWD] = useState("");
  return <Disclosure className="form-section" summary="Execution settings" defaultExpanded>
    <div className="section-content">
      <WorkingDirectoryField value={cwd} onChange={setCWD}
        hint="External launch default · /workspace/tools. Clear to inherit." />
    </div>
  </Disclosure>;
}

/** Edit the working directory or clear the field to inherit the displayed path. */
export const FormDisclosure: Story = {
  decorators: [withInspectorBody],
  render: () => <ExecutionDirectoryExample />,
};
