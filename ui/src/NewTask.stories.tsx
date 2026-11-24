import { Feedback } from "./controls";
import { Button } from "@gravity-ui/uikit";
import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { NewTask } from "./App";
import { loadMockNetwork, recentChats, trackerLookup } from "./storybook/mockNetwork";

const meta = {
  title: "Details/Create task",
  component: NewTask,
  tags: ["!autodocs"],
  loaders: [loadMockNetwork],
  beforeEach: ({ loaded }) => loaded.releaseNetwork,
  parameters: { msw: { handlers: [trackerLookup, recentChats] } },
} satisfies Meta<typeof NewTask>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Use the existing inspector form for creation. Tracker lookup and creation both use synthetic data. See ui/src/App.tsx. */
export const Form: Story = {
  args: { busy: false, onSave: async () => {} },
  render: function CreateTaskStory() {
    const [saved, setSaved] = useState(false);
    return <aside className="detail-panel" style={{ maxWidth: "var(--inspector-width)" }}>
      <div className="panel-header"><h2>New task</h2></div>
      {saved
        ? <div className="panel-body">
          <Feedback className="info-note" role="status">Example task saved.</Feedback>
          <Button type="button" onClick={() => setSaved(false)}>Create another example</Button>
        </div>
        : <NewTask busy={false} onSave={async () => setSaved(true)} />}
    </aside>;
  },
};
