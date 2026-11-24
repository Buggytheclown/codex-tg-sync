import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { SourceEditor } from "./SourceEditor";
import { NewSource } from "./App";
import { exampleSource } from "./storybook/boardFixture";

const meta = {
  title: "Polling/Source settings",
  component: SourceEditor,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "A source creates future cards. Edit its trigger and template using SourceEditor. The real Sources list is in the [board](?path=/story/board-task-board--with-details). See `ui/src/SourceEditor.tsx`." } } },
} satisfies Meta<typeof SourceEditor>;
export default meta;
type Story = StoryObj<typeof meta>;

function SourceExample({ type }: { type: Parameters<typeof exampleSource>[0] }) {
  const [task, setTask] = useState(() => exampleSource(type));
  return <aside className="detail-panel" style={{ maxWidth: "var(--inspector-width)" }}>
    <div className="panel-header"><span className="eyebrow">SOURCE SETTINGS</span></div>
    <div className="detail-heading"><h2>{task.title}</h2></div>
    <div className="panel-body">
      <SourceEditor task={task} busy={false} onSave={async (polling, enabled, version, name) => {
        const updated = { ...task, polling, title: name || task.title, column: enabled ? "polling" as const : "todo" as const, version: version + 1 };
        setTask(updated);
        return updated;
      }} onToggle={async (enabled, version) => {
        const updated = { ...task, column: enabled ? "polling" as const : "todo" as const, version: version + 1 };
        setTask(updated);
        return updated;
      }} />
    </div>
  </aside>;
}

/** Use the explicit Pause or Enable action to change whether the source is active. Edits stay in this example. */
export const ReviewSource: Story = {
  args: { busy: false, onSave: async () => exampleSource() },
  render: () => <SourceExample type="pr_review_source" />,
};

/** Open Source settings to edit its schedule and timezone, or review the template for the next task. */
export const CronSource: Story = { args: ReviewSource.args, render: () => <SourceExample type="cron" /> };

/** Open Source events to inspect how feedback and failed required checks are combined. */
export const FeedbackSource: Story = { args: ReviewSource.args, render: () => <SourceExample type="pr_changes_source" /> };

/** Connect a source with the same empty form and validation shown on the board. */
export const CreateSource: Story = {
  args: ReviewSource.args,
  render: () => <aside className="detail-panel" style={{ maxWidth: "var(--inspector-width)" }}>
    <div className="panel-header"><span className="eyebrow">NEW SOURCE</span></div>
    <NewSource busy={false} onSave={async input => ({ ...exampleSource(), ...input })} />
  </aside>,
};
