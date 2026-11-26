import { Button } from "@gravity-ui/uikit";
import { useState } from "react";
import { api } from "./api";
import { Feedback } from "./controls";
import type { RequestInfo, TaskCard } from "./model";

type LaunchCard = Pick<TaskCard, "id" | "column" | "source_key" | "requests">;

export function manualLaunch(task: LaunchCard) {
  return task.requests?.find(request => task.source_key === `manual_pr:${request.id}`);
}
export function ManualLaunchStatus({ task, compact }: { task: LaunchCard; compact?: boolean }) {
  const request = manualLaunch(task) as RequestInfo | undefined;
  const [sending, setSending] = useState(false);
  const [feedback, setFeedback] = useState("");
  if (!request) return null;
  const waiting = request.status === "pending_approval" || request.status === "failed";
  const label = request.status === "starting" ? "Starting Codex…" : waiting ? "Launch needs attention" :
    request.status === "outcome_unknown" ? "Launch outcome unknown" : "";
  if (!label) return null;
  if (compact) return <span className="manual-run-state" title={label}>{label}</span>;
  return <Feedback role={waiting || request.status === "outcome_unknown" ? "alert" : "status"}
    actions={waiting && task.column !== "done" && <Button size="s" disabled={sending} onClick={async () => {
      setSending(true);
      try {
        await api(`/v1/pr-process-runs/${task.id}/retry`, "POST", { request_id: request.id });
        setFeedback("Retry requested.");
      } catch(e) { setFeedback((e as Error).message); }
      finally {setSending(false);}
    }}>Retry this launch</Button>}>
    {label}{request.error_summary && ` · ${request.error_summary}`}{feedback && ` · ${feedback}`}
  </Feedback>;
}
