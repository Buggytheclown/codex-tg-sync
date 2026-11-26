import type { Meta, StoryObj } from "@storybook/react-vite";
import { ArcStatusBadge } from "./PRStatusBadge";
import { TaskExecutionBadge } from "./App";
import statusCatalog from "../../internal/model/pr_statuses.json";
import { StatusSelect } from "./controls";
import { useState } from "react";
import { columns, type Column } from "./model";

const meta = {
  title: "Elements/Statuses",
  component: ArcStatusBadge,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "Use ArcStatusBadge for Arcanum observations on a PR row or in details. Column status carries a separate meaning. See `ui/src/PRStatusBadge.tsx`." } } },
} satisfies Meta<typeof ArcStatusBadge>;
export default meta;
type Story = StoryObj<typeof meta>;

function StatusExample({ initial }: { initial: Column }) {
  const [value, setValue] = useState(initial);
  return <StatusSelect aria-label="Task status" view="clear" value={value} onChange={setValue} />;
}

/** Compare PR observations, board columns and Codex execution states together on the board surface. */
export const StatusOverview: Story = {
  render: () => <div style={{ display: "grid", gap: "var(--space-16)", maxWidth: "var(--story-status-width)" }}>
    <section style={{ display: "grid", gap: "var(--space-8)" }}>
      <h3>Arcanum PR</h3>
      <div style={{ display: "flex", gap: "var(--space-8)", flexWrap: "wrap" }}>
        {Object.keys(statusCatalog).map(code => <ArcStatusBadge key={code} status={{ common_status: code }} />)}
        <ArcStatusBadge status={{ common_status: "waiting_for_review", label: "Waiting for review", stale: true,
          last_success_at: "2026-01-15T09:00:00Z" }} />
        <ArcStatusBadge status={{ unavailable: true }} />
      </div>
    </section>
    <section style={{ display: "grid", gap: "var(--space-8)" }}>
      <h3>Task status</h3>
      <div style={{ display: "flex", gap: "var(--space-8)", flexWrap: "wrap" }}>
        {columns.map(value => <StatusExample key={value} initial={value} />)}
      </div>
    </section>
    <section style={{ display: "grid", gap: "var(--space-8)" }}>
      <h3>Codex execution</h3>
      <div className="detail-badges">
        <TaskExecutionBadge task={{ execution: { last_seen_turn_status: "running" } }} />
        <TaskExecutionBadge task={{ execution: { last_seen_turn_status: "completed" } }} />
      </div>
    </section>
  </div>,
};
