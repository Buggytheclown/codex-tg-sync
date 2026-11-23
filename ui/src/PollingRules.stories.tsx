import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { PollingRules } from "./PollingRules";
import { exampleWaiting } from "./storybook/boardFixture";

const meta = {
  title: "Polling/Task rules",
  component: PollingRules,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "Use rule cards to edit the event, resulting status and prompt separately. See `ui/src/PollingRules.tsx` and the [full workflow](?path=/story/details-task-inspector--polling) in the inspector." } } },
} satisfies Meta<typeof PollingRules>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Edit a focused rule without leaving the list of conditions and actions. */
export const EditRule: Story = {
  args: { value: exampleWaiting(), onChange: () => {} },
  render: function Editor() {
    const [value, setValue] = useState(exampleWaiting);
    return <div className="panel-body" style={{ maxWidth: 480 }}><PollingRules value={value} onChange={setValue} /></div>;
  },
};
