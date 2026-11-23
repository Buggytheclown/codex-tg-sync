import type { Meta, StoryObj } from "@storybook/react-vite";

const meta = {
  title: "Elements/Board controls",
  tags: ["autodocs"],
  parameters: {
    docs: { description: { component: "Prefer an existing control below. Shared styling is in `ui/src/style.css`. See the [task inspector](?path=/story/details-task-inspector--overview) for tabs and the [task board](?path=/story/board-task-board--with-details) for header controls in context." } },
  },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

/** Use primary for the main form action, default for its companion, and quiet for an inline action such as adding an event condition. */
export const FormActions: Story = {
  render: () => <div style={{ display: "grid", gap: 12, justifyItems: "start" }}>
    <div className="form-actions" style={{ margin: 0 }}>
      <button className="primary" type="button">Save settings</button>
      <button type="button">Cancel</button>
    </div>
    <button className="quiet" type="button">+ AND</button>
    <button className="icon-button" type="button" aria-label="Close editor">×</button>
    <button className="primary" type="button" disabled>Saving…</button>
  </div>,
};

/** Use a regular link for navigation. See the task footer and board lane for links to external services. */
export const Links: Story = {
  render: () => <a href="#example-source">Open source ↗</a>,
};

/** Keep the search with board-wide actions in the header. See ui/src/App.tsx. */
export const Search: Story = {
  render: () => <div className="header-board-tools"><label className="search">
    <span aria-hidden="true">⌕</span>
    <input aria-label="Search tasks" placeholder="Find a task…" />
    <kbd>⌕</kbd>
  </label></div>,
};

/** Use a checkbox for an independent setting saved together with a form. */
export const Checkbox: Story = {
  render: () => <label className="check-line"><input type="checkbox" defaultChecked />Source enabled</label>,
};

/** Use a disclosure to keep advanced settings available inside a form. */
export const FormDisclosure: Story = {
  render: () => <details className="form-section"><summary>Execution settings</summary>
    <p className="note section-content">Shared by this task’s prompts.</p>
  </details>,
};
