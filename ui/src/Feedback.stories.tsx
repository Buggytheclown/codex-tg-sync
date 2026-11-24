import { withInspectorBody } from "./storybook/inspectorBody";
import { Feedback } from "./controls";
import { Button } from "@gravity-ui/uikit";
import type { Meta, StoryObj } from "@storybook/react-vite";

const meta = {
  decorators: [withInspectorBody],
  title: "Elements/Feedback",
  tags: ["autodocs"],
  parameters: {
    docs: { description: { component: [
      "Use validation feedback beside its field or within its form. See [PR link](?path=/story/details-pr-link--save-error).",
      "Keep save errors and retry actions in the affected editor. See [Overview save](?path=/story/details-task-inspector--retry-save) and [detail load](?path=/story/board-task-board--retry-details).",
      "Use a status note for a local result and a board banner when a refresh affects the board as a whole. See `ui/src/App.tsx` and `ui/src/style.css`.",
    ].join("\n\n") } },
  },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

const feedbackGroup = { display: "grid", gap: "var(--space-8)" };

/** Compare local form feedback with an error affecting the entire board. The buttons show placement. */
export const Overview: Story = {
  render: () => <div style={{ display: "grid", gap: "var(--space-16)" }}>
    <section style={feedbackGroup}>
      <h3>Form validation</h3>
      <Feedback role="alert">Enter a positive PR ID or an Arcanum review URL.</Feedback>
    </section>
    <section style={feedbackGroup}>
      <h3>Save error</h3>
      <Feedback actions={<Button type="button">Retry overview save</Button>}>Could not save the task.</Feedback>
    </section>
    <section style={feedbackGroup}>
      <h3>Saved</h3>
      <Feedback role="status">Settings saved.</Feedback>
    </section>
    <section style={feedbackGroup}>
      <h3>Board refresh error</h3>
      <Feedback actions={<Button type="button">Refresh</Button>}>Could not refresh the board.</Feedback>
    </section>
    <section style={feedbackGroup}>
      <h3>PR auto-linking</h3>
      <Feedback role="status" theme="warning">PR auto-linking paused while the personal PR lists are incomplete.</Feedback>
    </section>
  </div>,
};
