import type { Meta, StoryObj } from "@storybook/react-vite";
import { useState } from "react";
import { Field } from "./forms";
import { ChipSelect } from "./ChipSelect";

const meta = {
  title: "Elements/Fields",
  component: Field,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "See `ui/src/forms.tsx` for Field and `ui/src/ChipSelect.tsx` for the compact selector. Use Field for persistent labels and help text." } } },
} satisfies Meta<typeof Field>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Use this pattern for a form field with a format or range that benefits from a persistent hint. */
export const WithHint: Story = {
  args: { label: "Cron schedule", hint: "Daily or one weekday (0–6), for example 0 9 * * 1.", children: <input defaultValue="0 9 * * 1" /> },
};

/** Use a textarea for prompts and descriptions where line breaks should be preserved. */
export const Multiline: Story = {
  args: { label: "Description", children: <textarea rows={3} defaultValue="Check payment retries.&#10;Confirm the expected behavior." /> },
};

/** Place a validation message next to the form that owns the value. */
export const ValidationError: Story = {
  args: { label: "PR ID", hint: "Enter a positive numeric ID.", children: <input aria-invalid="true" defaultValue="pending" /> },
  render: args => <form>
    <Field {...args} />
    <p className="error-note" role="alert">Enter the numeric PR ID.</p>
  </form>,
};

/** Use a compact ChipSelect for an editable status among a fixed set of options. */
export const CompactSelector: Story = {
  args: WithHint.args,
  render: function Selector() {
    const [value, setValue] = useState("todo");
    return <div className="detail-badges">
      <ChipSelect label="Move task" className="column-select" value={value} onChange={setValue}
        options={[{ value: "inbox", label: "Inbox" }, { value: "todo", label: "TODO" }, { value: "polling", label: "Polling" }]} />
    </div>;
  },
};
