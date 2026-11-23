import type { Meta, StoryObj } from "@storybook/react-vite";

const meta = {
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

/** Compare local form feedback with an error affecting the entire board. The buttons show placement. */
export const Overview: Story = {
  render: () => <div style={{ display: "grid", gap: 12, maxWidth: 540 }}>
    <section>
      <h3>Form validation</h3>
      <p className="error-note" role="alert">Enter a positive PR ID or an Arcanum review URL.</p>
    </section>
    <section>
      <h3>Save error</h3>
      <div className="overview-save">
        <p className="error-note" role="alert">Could not save the task.</p>
        <button type="button">Retry overview save</button>
      </div>
    </section>
    <section>
      <h3>Saved</h3>
      <p className="info-note" role="status">Settings saved.</p>
    </section>
    <section>
      <h3>Board refresh error</h3>
      <div className="error-banner" role="alert">
        <span>Could not refresh the board.</span>
        <button type="button">Refresh</button>
      </div>
    </section>
  </div>,
};
