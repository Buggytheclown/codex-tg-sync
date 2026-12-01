import { withInspectorBody } from "./storybook/inspectorBody";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { Button, Checkbox as GravityCheckbox, Link } from "@gravity-ui/uikit";
import { BoardInput } from "./controls";
import { ExecutionSettingsSection } from "./forms";
import { expect, screen } from "storybook/test";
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

function ExecutionSettingsExample() {
  const [values, setValues] = useState({ cwd: "", model: "", reasoning_effort: "" });
  return <ExecutionSettingsSection value={values} onChange={setValues}
    hints={{
      cwd: "External launch default · /workspace/tools. Clear to inherit.",
      model: "External launch default · example-review-model. Clear to inherit.",
      reasoning_effort: "PR review source · medium. Choose Default to inherit.",
    }} />;
}

/** The same execution settings used by PR processes, tasks and sources. */
export const FormDisclosure: Story = {
  decorators: [withInspectorBody],
  render: () => <ExecutionSettingsExample />,
  play: async ({ canvas, userEvent }) => {
    const trigger = canvas.getByRole("button", { name: "Execution settings" });
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(trigger);
    const cwd = canvas.getByRole("textbox", { name: "Working directory" });
    await userEvent.type(cwd, "/workspace/project");
    await expect(cwd).toHaveValue("/workspace/project");
    await userEvent.clear(cwd);
    await expect(cwd).toHaveValue("");
    const reasoning = canvas.getByRole("combobox", { name: "Reasoning" });
    const model = canvas.getByRole("textbox", { name: "Model" });
    await expect(reasoning.getBoundingClientRect().height).toBeCloseTo(model.closest(".g-text-input__content")!.getBoundingClientRect().height);
    const modelField = model.closest(".field")!.getBoundingClientRect();
    const reasoningField = reasoning.closest(".field")!.getBoundingClientRect();
    if (reasoningField.top > modelField.top) {
      await expect(reasoningField.top - modelField.bottom).toBeCloseTo(16);
    }
    await userEvent.click(reasoning);
    await userEvent.click(await screen.findByRole("option", { name: "high" }));
    await expect(reasoning).toHaveTextContent("high");
  },
};
