import ArrowUturnCcwLeft from "@gravity-ui/icons/ArrowUturnCcwLeft";
import Ban from "@gravity-ui/icons/Ban";
import Check from "@gravity-ui/icons/Check";
import CheckDouble from "@gravity-ui/icons/CheckDouble";
import Clock from "@gravity-ui/icons/Clock";
import Comment from "@gravity-ui/icons/Comment";
import Ellipsis from "@gravity-ui/icons/Ellipsis";
import Eye from "@gravity-ui/icons/Eye";

type Decision = { label: string; icon: typeof Check; tone: string };
const decisions = new Map<string, Decision>([
  ["ship", { label: "Ship", icon: Check, tone: "success" }],
  ["sticky_ship", { label: "Sticky ship", icon: CheckDouble, tone: "success" }],
  ["block_merge", { label: "Merge blocked", icon: Ban, tone: "danger" }],
  ["comment", { label: "Commented", icon: Comment, tone: "info" }],
  ["review_in_progress", { label: "Review in progress", icon: Eye, tone: "info" }],
  ["waiting_for_changes", { label: "Waiting for changes", icon: ArrowUturnCcwLeft, tone: "warning" }],
  ["needs_work", { label: "Needs work", icon: ArrowUturnCcwLeft, tone: "warning" }],
  ["unknown", { label: "Unknown review action", icon: Ellipsis, tone: "neutral" }],
]);

export function PRParticipant({ name, reviewer, action }: { name: string; reviewer?: boolean; action?: string }) {
  const decision = action ? decisions.get(action) ?? { label: action, icon: Ellipsis, tone: "neutral" }
    : { label: "Waiting for review", icon: Clock, tone: "neutral" };
  const hint = reviewer ? `Reviewer: ${name} · ${decision.label}` : `Author: ${name}`;
  return <span className="pr-avatar" role="img" aria-label={hint} title={hint}>
    <span aria-hidden="true">{name.slice(0, 1).toUpperCase()}</span>
    <img key={name} src={`https://center.yandex-team.ru/user/avatar/${encodeURIComponent(name)}/32/square`}
      alt="" loading="lazy" referrerPolicy="no-referrer" onError={e => { e.currentTarget.hidden = true; }} />
    {reviewer && <span className={`pr-avatar-decision ${decision.tone}`} aria-hidden="true">
      <decision.icon width={12} height={12} />
    </span>}
  </span>;
}
