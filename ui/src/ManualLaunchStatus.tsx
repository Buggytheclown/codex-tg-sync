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

export function PollingLaunchStatus({ task }: { task: Omit<LaunchCard, "requests"> & { requests: RequestInfo[] } }) {
  const request = [...task.requests].reverse().find(request => request.release_retry ||
    (request.pr_polling_launch && (request.status === "failed" || request.status === "outcome_unknown")));
  const [last, setLast] = useState<{ id: string; pending?: boolean; accepted?: boolean; error?: string }>();
  if (!request || task.column === "done") return null;
  const attempt = last?.id === request.id ? last : undefined;
  const retry = request.release_retry || request.pr_polling_retry;
  const label = request.status === "outcome_unknown" ? "Launch outcome unknown" :
    request.release_retry ? "Синк прервался до отправки промпта" : "PR launch failed";
  return <Feedback role="alert"
    actions={retry && <Button size="s" disabled={attempt?.pending || attempt?.accepted} onClick={async () => {
      setLast({ id: request.id, pending: true });
      try {
        await api(`/v1/tasks/${task.id}/launch-retry`, "POST", { request_id: request.id });
        setLast({ id: request.id, accepted: true });
      } catch (err) {
        setLast({ id: request.id, error: (err as Error).message });
      }
    }}>Retry</Button>}>
    {request.error_summary || label}{attempt?.error && ` · ${attempt.error}`}
  </Feedback>;
}
