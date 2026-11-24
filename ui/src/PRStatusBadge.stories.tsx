import type { Meta, StoryObj } from "@storybook/react-vite";
import { ArcStatusBadge } from "./PRStatusBadge";
import { TaskExecutionBadge } from "./App";
import { labels } from "./model";

const meta = {
  title: "Elements/Statuses",
  component: ArcStatusBadge,
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "Use ArcStatusBadge for Arcanum observations on a PR row or in details. Column status carries a separate meaning. See `ui/src/PRStatusBadge.tsx`." } } },
} satisfies Meta<typeof ArcStatusBadge>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Compare PR observations, board columns and Codex execution states together on the board surface. */
export const StatusOverview: Story = {
  render: () => <div style={{ display: "grid", gap: "var(--space-16)", maxWidth: "var(--story-status-width)" }}>
    <section style={{ display: "grid", gap: "var(--space-8)" }}>
      <h3>Arcanum PR</h3>
      <div style={{ display: "flex", gap: "var(--space-8)", flexWrap: "wrap" }}>
        <ArcStatusBadge status={{ common_status: "draft", label: "Draft" }} />
        <ArcStatusBadge status={{ common_status: "waiting_for_review", label: "Waiting for review" }} />
        <ArcStatusBadge status={{ common_status: "waiting_for_checks", label: "Waiting for checks" }} />
        <ArcStatusBadge status={{ common_status: "waiting_for_changes", label: "Waiting for changes" }} />
        <ArcStatusBadge status={{ lifecycle: "open", common_status: "review_completed", label: "Review completed" }} />
        <ArcStatusBadge status={{ common_status: "ready_to_merge", label: "Ready to merge" }} />
        <ArcStatusBadge status={{ lifecycle: "open", common_status: "conflicts" }} />
        <ArcStatusBadge status={{ lifecycle: "merged", label: "Merged" }} />
        <ArcStatusBadge status={{ common_status: "waiting_for_review", label: "Waiting for review", stale: true,
          last_success_at: "2026-01-15T09:00:00Z" }} />
        <ArcStatusBadge status={{ unavailable: true }} />
      </div>
    </section>
    <section style={{ display: "grid", gap: "var(--space-8)" }}>
      <h3>Board column</h3>
      <div style={{ display: "flex", gap: "var(--space-8)", flexWrap: "wrap" }}>
        {Object.entries(labels).map(([column, name]) => <div className={`column ${column}`} key={column}>
          <div className="column-heading"><h2><span className="column-dot" />{name}</h2></div>
        </div>)}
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
