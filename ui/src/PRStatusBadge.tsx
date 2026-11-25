import { Label } from "@gravity-ui/uikit";
import statusCatalog from "../../internal/model/pr_statuses.json";
import { effectivePRID, type TaskCard } from "./model";

type StatusTone = "info" | "warning" | "danger" | "success" | "draft" | "neutral";
const statuses = new Map(Object.entries(statusCatalog));

export function PRStatusBadge({ task }: { task: TaskCard }) {
  if (!effectivePRID(task)) return null;
  return <ArcStatusBadge status={task.pr_status} />;
}

export function ArcStatusBadge({ status }: { status?: Partial<NonNullable<TaskCard["pr_status"]>> }) {
  const lifecycle = status?.lifecycle;
  const reportedLabel = status?.label?.replace(/^Unknown · /, "");
  const state = lifecycle === "merged" || lifecycle === "discarded" ? lifecycle : status?.common_status || lifecycle;
  // Older search snapshots can contain only the generated label for a full_status.
  const code = state || reportedLabel || "";
  const entry = statuses.get(code) ?? (state ? undefined : Object.values(statusCatalog).find(item => item.label === reportedLabel));
  const knownLabel = entry?.label || state || reportedLabel;
  const tone = (entry?.tone ?? "neutral") as StatusTone;
  const label = knownLabel || (status?.unavailable ? "Unavailable" : "—");
  const title = status?.last_success_at
    ? `Last checked ${new Date(status.last_success_at).toLocaleString()}${status.stale ? " · awaiting a fresh observation" : ""}`
    : knownLabel || (status?.unavailable ? "Arc status is currently unavailable" : "Arc status has not been checked yet");
  return <Label className={`arc-status arc-status-${tone}${status?.stale ? " stale" : ""}`}
    size="xs" theme={tone === "draft" || tone === "neutral" ? "unknown" : tone} title={title}>
    {label}{status?.stale && <span className="arc-status-stale" aria-label="Arc status is stale">↻</span>}
  </Label>;
}
