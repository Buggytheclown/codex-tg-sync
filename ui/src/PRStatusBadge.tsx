import { Label } from "@gravity-ui/uikit";
import { effectivePRID, type TaskCard } from "./model";

export function PRStatusBadge({ task }: { task: TaskCard }) {
  if (!effectivePRID(task)) return null;
  return <ArcStatusBadge status={task.pr_status} />;
}

export function ArcStatusBadge({ status }: { status?: Partial<NonNullable<TaskCard["pr_status"]>> }) {
  const state = status?.lifecycle === "merged" ? "merged" : status?.common_status;
  const tone = state === "merged" || state === "ready_to_merge" || state === "review_completed" ? "success"
    : state === "waiting_for_review" || state === "waiting_for_checks" ? "info"
    : state === "waiting_for_changes" ? "warning"
    : state === "conflicts" ? "danger"
    : state === "draft" ? "draft" : "neutral";
  const knownLabel = state === "conflicts" ? "Conflicts" : status?.label;
  const label = knownLabel || (status?.unavailable ? "Unavailable" : "—");
  const title = status?.last_success_at
    ? `Last checked ${new Date(status.last_success_at).toLocaleString()}${status.stale ? " · awaiting a fresh observation" : ""}`
    : knownLabel || (status?.unavailable ? "Arc status is currently unavailable" : "Arc status has not been checked yet");
  return <Label className={`arc-status arc-status-${tone}${status?.stale ? " stale" : ""}`}
    size="xs" theme={tone === "draft" || tone === "neutral" ? "unknown" : tone} title={title}>
    {label}{status?.stale && <span className="arc-status-stale" aria-label="Arc status is stale">↻</span>}
  </Label>;
}
