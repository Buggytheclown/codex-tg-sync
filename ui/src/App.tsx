import ArrowDown from "@gravity-ui/icons/ArrowDown";
import ArrowUp from "@gravity-ui/icons/ArrowUp";
import Minus from "@gravity-ui/icons/Minus";
import FileText from "@gravity-ui/icons/FileText";
import CodePullRequest from "@gravity-ui/icons/CodePullRequest";
import { PRActionMenu } from "./PRActionMenu";
import { listPRProcesses, PRProcessDialog, type PRProcessAction } from "./PRProcessDialog";
import { ManualLaunchStatus, PollingLaunchStatus, manualLaunch } from "./ManualLaunchStatus";
import { LaunchApproval } from "./LaunchApproval";
import { FixChatName } from "./CreateChat";
import { BoardHistoryDialog } from "./BoardHistoryDialog";
import { TaskHistoryEvent } from "./TaskHistoryEvent";
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { api, APIError } from "./api";
import { compareTasks, placeTask } from "./taskOrder";
import { DoneArchive } from "./DoneArchive";
import { BoardMotion } from "./boardMotion";
import { BoardLanes } from "./BoardLanes";
import { BoardSection } from "./BoardSection";
import { BoardBrand } from "./BoardBrand";
import type { DropPosition } from "./boardMotion";
import type { Column, Polling, Priority, Task, TaskCard as Card, TaskEvent, SourceKind } from "./model";
import {
  compactTask,
 effectivePRID,
  codexURL,
  columns,
  emptyConfig,
  executionLabel,
  formatTime,
  isSource,
  labels,
  pollingProblem,
  safeExternalURL,
  parseThreadID,
  arcanumReviewLink,
  taskSourceKind,
} from "./model";
import { Field, TaskChatDialog } from "./forms";
import { EditIcon, ScheduleIcon, ServiceIcon, SourceIcon } from "./ServiceIcons";

type Panel = "details" | "new-task" | "new-source";
import { SourceEditor } from "./SourceEditor";
import { WorkflowForm } from "./Workflow";
import { TicketControl } from "./TicketControl";
import { ticketLabel, trackerTicketKey } from "./ticket";
import { NewTaskChatField } from "./NewTaskChatField";
import { PRControl } from "./PRControl";
import { DetailPlaceholder } from "./DetailPlaceholder";
import { useDetailPresence } from "./useDetailPresence";
import { DescriptionField } from "./DescriptionField";
import { BoardInput, BoardSelect, BoardTextArea, Feedback, StatusSelect } from "./controls";
import { Button, Card as GravityCard, Disclosure, Label, Link, Tab as GravityTab, TabList } from "@gravity-ui/uikit";
import { CardPollers, CompactPoller } from "./CardPollers";
import { PRStatusBadge } from "./PRStatusBadge";
import { PRDoneDialog } from "./PRDoneDialog";
import {
  acceptPersonalBoard, cardMatchesQuery, isClosedPR, loadingPersonalBoard, personalBoardLayout,
  personalListNotice, ReleaseGroupHeader, PausedWatchMarker, PRLaneHeader, type BoardSectionID, type InlineEditLocation,
} from "./PersonalPRBoard";
import type { PersonalBoard } from "./PersonalPRBoard";
import { browserViewStorage, personalPRSnapshotPath, usePRBoardPreferences } from "./usePRBoardPreferences";
import type { BoardViewStorage } from "./usePRBoardPreferences";
const priorityOptions = [{ value: "low", label: "Low", icon: "↓" }, { value: "normal", label: "Normal", icon: "—" }, { value: "high", label: "High", icon: "↑" }] as const;
type Tab = "overview" | "polling" | "history";
type OverviewValues = { title: string; description: string; priority: Priority };
const overviewValues = (task: Task): OverviewValues => ({ title: task.title, description: task.description, priority: task.priority || "normal" });
const sameOverview = (a: OverviewValues, b: OverviewValues) => a.title === b.title && a.description === b.description && a.priority === b.priority;

// App owns these task-specific drafts so a blurred edit can finish after its
// editor is closed. Only the latest blurred snapshot is queued, never typing
// that is still focused. Exact owned replies permit later commands to rebase.
class OverviewDraft {
  baseline: Task;
  latest: Task;
  values: OverviewValues;
  queued?: OverviewValues;
  pending?: Promise<void>;
  busy = false;
  composing = false;
  failed = false;
  message = "";
  error = "";
  notify = () => {};
  deltas = new Map<number, { before: OverviewValues; after: OverviewValues; version: number }>();
  constructor(task: Task, private onSave: (input: unknown) => Promise<Task>, private onError: (message: string) => void) {
    this.baseline = this.latest = task;
    this.values = overviewValues(task);
  }
  get stale() { return this.baseline.version !== this.latest.version; }
  receive(task: Task) {
    if (task.version < this.latest.version) return;
    this.latest = task;
    if (this.pending || task.version <= this.baseline.version) return;
    const previous = overviewValues(this.baseline);
    const priorityUnedited = this.values.priority === previous.priority;
    if (task.title === previous.title && task.description === previous.description &&
      ((task.priority || "normal") === previous.priority || priorityUnedited)) {
      if (priorityUnedited) this.values.priority = task.priority || "normal";
      if (this.queued?.priority === previous.priority) this.queued.priority = task.priority || "normal";
      this.baseline = task;
    }
    this.notify();
  }
  enqueue(explicit = false) {
    // An unchanged focus cycle must not replay a failed/ambiguous request.
    if (this.failed && !explicit && this.queued && sameOverview(this.values, this.queued)) return;
    this.queued = { ...this.values };
    this.failed = false;
    this.error = "";
    void this.flush();
  }
  reject(message: string) {
    this.failed = true;
    this.error = message;
    this.message = "";
    this.onError(message);
    this.notify();
  }
  flush(force = false): Promise<void> {
    if (this.pending) return this.pending;
    if (!this.queued || this.failed || this.composing || (this.busy && !force)) return Promise.resolve();
    const values = this.queued;
    if (!values.title.trim()) {
      this.reject("Enter a title before saving Overview.");
      return Promise.resolve();
    }
    if (this.stale) {
      this.reject("Reload latest settings before saving. Your draft has been preserved.");
      return Promise.resolve();
    }
    this.queued = undefined;
    if (sameOverview(values, overviewValues(this.baseline))) return Promise.resolve();
    const baseline = this.baseline;
    this.message = "Saving overview…";
    this.error = "";
    this.pending = (async () => {
      try {
        const updated = await this.onSave({ expected_version: baseline.version, ...values, source_url: baseline.source_url, config: baseline.config });
        const sameOwned = sameOverview(overviewValues(updated), { ...values, title: values.title.trim() });
        if (updated.version > baseline.version + 1 && !sameOwned) {
          this.baseline = { ...baseline, ...values, version: baseline.version + 1 };
          this.reject("This task changed after saving. Reload latest settings before saving again.");
          return;
        }
        if (updated.version === baseline.version + 1) {
          this.deltas.set(baseline.version, { before: overviewValues(baseline), after: overviewValues(updated), version: updated.version });
        }
        this.baseline = updated;
        if (updated.version >= this.latest.version) this.latest = updated;
        const current = this.values;
        this.values = {
          title: current.title === values.title ? updated.title : current.title,
          description: current.description === values.description ? updated.description : current.description,
          priority: current.priority === values.priority ? updated.priority || "normal" : current.priority,
        };
        if (this.queued) for (const key of ["title", "description", "priority"] as const) {
          if (this.queued[key] === values[key]) this.queued = { ...this.queued, [key]: overviewValues(updated)[key] };
        }
        this.message = "Overview saved.";
        this.onError("");
      } catch (err) {
        this.queued ||= values;
        this.reject((err as Error).message);
      } finally {
        this.pending = undefined;
        this.receive(this.latest);
        this.notify();
        if (!this.busy) void this.flush();
      }
    })();
    this.notify();
    return this.pending;
  }
  async settle() {
    if (!this.pending && (!this.queued || this.failed || !this.queued.title.trim())) return;
    // A command that already received its click may drain its own task's queue
    // even while the board is busy with that command.
    do { await this.flush(true); } while (this.pending || (this.queued && !this.failed && !this.composing));
    if (this.failed) throw new Error(this.error);
  }
  rebase(input: Record<string, unknown>, overviewFields = false) {
    let body = { ...input };
    let delta = this.deltas.get(body.expected_version as number);
    while (delta) {
      if (overviewFields) for (const key of ["title", "description", "priority"] as const) {
        if (key in body && body[key] === delta.before[key]) body[key] = delta.after[key];
      }
      body.expected_version = delta.version;
      delta = this.deltas.get(delta.version);
    }
    return body;
  }
  reload() {
    this.baseline = this.latest;
    this.values = overviewValues(this.latest);
    this.queued = undefined;
    this.failed = false;
    this.message = this.error = "";
    this.onError("");
    this.notify();
  }
}
export function CardHeading({ task, sourceKind }: {
  task: Pick<Card, "card_type" | "title">;
  sourceKind?: SourceKind;
}) {
  return <>
    <span className="card-top">
      <span className="card-grip" aria-hidden="true">⠿</span>
      <span className="eyebrow">{(task.card_type || "task").toUpperCase()}</span>
    </span>
    <span className="card-title">
      <strong>{sourceKind && <><SourceIcon kind={sourceKind} />{" "}</>}{task.title}</strong>
    </span>
  </>;
}

export function CardPriority({ task, disabled, onChange, compact }: {
  compact?: boolean;
  task: Pick<Card, "priority" | "title">;
  disabled?: boolean;
  onChange: (priority: Priority) => void;
}) {
  const current = priorityOptions.find(option => option.value === task.priority) ?? priorityOptions[1];
  const PriorityIcon = current.value === "high" ? ArrowUp : current.value === "low" ? ArrowDown : Minus;
  return <BoardSelect className={`card-priority ${task.priority || "normal"}`} aria-label={`Priority for ${task.title}`}
    title={`${task.priority || "normal"} priority`} value={task.priority || "normal"} disabled={disabled}
    options={priorityOptions} selectedText={compact ? <><PriorityIcon width={16} height={16} aria-hidden="true" /><span className="row-sr-only">{current.label}</span></> : undefined} onChange={onChange} align="end" view="clear" />;
}

export function CardFooter({ task, disabled, linking, onTicket, onTicketEdit, onToggleChat }: {
  task: Card;
  disabled: boolean;
  linking: boolean;
  onTicket?: (url: string, version: number) => Promise<Card>;
  onTicketEdit: (editing: boolean) => void;
  onToggleChat?: () => void;
}) {
  return <div className="card-controls">
    {onTicket && task.card_type !== "pr" && <TicketControl task={task} busy={disabled} onSave={onTicket} onEditingChange={onTicketEdit} />}
    <CodexConnection task={task} linking={linking} disabled={disabled || !onToggleChat} onToggle={() => onToggleChat?.()} />
  </div>;
}

export function TaskCard({
  task,
  sourceKind,
  selected,
  onSelect,
  onApprove,
  onOpenLaunches,
  onPriority,
  onTicket,
  onLink,
  controlsDisabled = false,
  grabbed = false,
  saving = false,
  disabled = false,
  onDragStart,
  onDragEnd,
  onPointerDown,
  pausedWatch,
  boardLane,
  boardSection,
  boardRoles,
  onInlineEditing,
  onMove,
}: {
  onMove?: (column: Column) => void;
  task: Card;
  sourceKind?: SourceKind;
  selected: boolean;
  onSelect: () => void;
  onApprove?: (id: string) => Promise<void>;
  onOpenLaunches?: () => void;
  onPriority?: (priority: Priority) => Promise<void>;
  onTicket?: (url: string, version: number) => Promise<Card>;
  onLink?: (threadID: string, version: number) => Promise<Task>;
  controlsDisabled?: boolean;
  grabbed?: boolean;
  saving?: boolean;
  disabled?: boolean;
  onDragStart?: (e: React.DragEvent<HTMLButtonElement>) => void;
  onDragEnd?: () => void;
  onPointerDown?: (e: React.PointerEvent<HTMLButtonElement>) => void;
  pausedWatch?: boolean;
  boardLane?: string;
  boardSection?: BoardSectionID;
  boardRoles?: string;
  onInlineEditing?: (id: string, location: InlineEditLocation) => () => void;
}) {
  const [linking, setLinking] = useState(false);
  const [editingTicket, setEditingTicket] = useState(false);
  const [pointerFocus, setPointerFocus] = useState(false);
  const [controlError, setControlError] = useState("");
  const [approvalError, setApprovalError] = useState<{ id: string; message: string }>();
  const editingInline = linking || editingTicket;
  const rolesAtEdit = useRef({ initial: boardRoles, changed: false });
  useLayoutEffect(() => {
    if (!editingInline) rolesAtEdit.current = { initial: boardRoles, changed: false };
    else if (rolesAtEdit.current.initial !== boardRoles) rolesAtEdit.current.changed = true;
  }, [boardRoles, editingInline]);
  useLayoutEffect(() => {
    if (!editingInline || !onInlineEditing) return;
    return onInlineEditing(task.id, { lane: boardLane, section: boardSection, roles: rolesAtEdit.current });
  }, [editingInline, onInlineEditing, boardLane, boardSection, task.id]);
  const titleButton = (
    <button
      className={`task-card ${selected ? "selected" : ""}${grabbed ? " grabbed" : ""}${saving ? " saving" : ""}`}
      title={onMove ? task.title : undefined}
      aria-label={onMove ? `${(task.card_type || "task").toUpperCase()} ${task.title}` : undefined}
      data-task-id={task.id}
      aria-busy={saving}
      onClick={onSelect}
      data-pointer-focus={pointerFocus || undefined}
      onPointerDown={e => {
        onPointerDown?.(e);
        // The drag handler focuses the button programmatically during a click.
        if (e.button === 0 && document.activeElement === e.currentTarget) setPointerFocus(true);
      }}
      onBlur={() => setPointerFocus(false)}
      onKeyDown={() => setPointerFocus(false)}
      draggable={!disabled}
      onDragEnd={onDragEnd}
      onDragStart={(e) => {
        e.dataTransfer.setData("text/task-id", task.id);
        e.dataTransfer.effectAllowed = "move";
        onDragStart?.(e);
      }}
      aria-pressed={selected}
    >
      {saving && (
        <span className="save-badge" role="status">
          Saving position…
        </span>
      )}
      {onMove ? <span className="card-title"><strong><span className="card-grip" aria-hidden="true">
        {task.card_type === "pr" ? <CodePullRequest /> : task.card_type === "schedule" ? <ScheduleIcon /> : <FileText />}
      </span><span className="row-title-text">{task.title}</span>{sourceKind && <SourceIcon kind={sourceKind} />}</strong></span> : <>
        <CardHeading task={task} sourceKind={sourceKind} />
        <CardPollers polling={task.polling} column={task.column} />
      </>}
      {manualLaunch(task) && <ManualLaunchStatus task={task} compact />}
      {task.requests?.some(r => task.source_key !== `manual_pr:${r.id}` && r.status === "starting") &&
        <span className="manual-run-state" role="status">Starting Codex…</span>}
      {task.requests?.some(r => task.source_key !== `manual_pr:${r.id}` && r.status === "outcome_unknown") &&
        <span className="manual-run-state">Launch outcome unknown</span>}
    </button>
  );
  const priorityField = <CardPriority task={task} compact={!!onMove} disabled={controlsDisabled || !onPriority}
    onChange={priority => {
      setControlError("");
      void onPriority?.(priority).catch(err => setControlError(err.message));
    }} />;
  const toggleChat = onLink ? () => setLinking(!linking) : undefined;
  const approvals = task.requests?.filter(r => r.can_approve) || [];
  const approval = approvals.length === 1 ? approvals[0] : undefined;
  const launchAction = approval && onApprove
    ? <LaunchApproval key={approval.id} disabled={controlsDisabled} onApprove={() => onApprove(approval.id)}
      onError={message => setApprovalError({ id: approval.id, message })} />
    : approvals.length > 1 && <Button type="button" size="s" view="outlined" disabled={controlsDisabled}
      onClick={onOpenLaunches || onSelect}>{approvals.length} approvals</Button>;
  const problem = controlError || (approval && (
    (approvalError?.id === approval.id && approvalError.message) || approval.error_summary
  ));
  return (
    <GravityCard view="outlined" className={`card-with-link${onMove ? " board-row" : ""}${boardLane ? " board-row-linked" : ""}${selected ? " selected" : ""}${grabbed ? " grabbed" : ""}${saving ? " saving" : ""}`}>
    {onMove ? <div className="board-row-fields">
      {pausedWatch && <PausedWatchMarker hint="PR watch paused. Review the chat, then return this card to Polling." />}
      <CodexConnection task={task} linking={linking} disabled={controlsDisabled || !onLink} onToggle={() => toggleChat?.()} />
      {priorityField}
      <StatusSelect className="row-status" aria-label={`Status for ${task.title}`} value={task.column} view="clear" disabled={controlsDisabled} onChange={onMove} />
      <span className="row-poll"><CompactPoller polling={task.polling} column={task.column} /></span>
      <div className="row-ticket">{onTicket && task.card_type !== "pr"
        ? <TicketControl task={task} busy={controlsDisabled} onSave={onTicket} onEditingChange={setEditingTicket} />
        : <span title="Tracker unavailable for PR cards"><ServiceIcon service="tracker" className="connection-empty-icon" /></span>}</div>
      <div className="row-title-actions">{titleButton}{launchAction}</div>
    </div> : <>{titleButton}{priorityField}
      <CardFooter task={task} disabled={controlsDisabled} linking={linking} onTicket={onTicket}
        onTicketEdit={setEditingTicket} onToggleChat={toggleChat} /></>}
    {linking && onLink && <TaskChatDialog task={task} busy={controlsDisabled} onLink={onLink} submitLabel={task.thread_id ? "Save chat" : "Link chat"} onClose={() => setLinking(false)} />}
    {problem && <Feedback role="alert" className="error-note">{problem}</Feedback>}
    </GravityCard>
  );
}
export function App({ getViewStorage = browserViewStorage }: { getViewStorage?: () => BoardViewStorage } = {}) {
  const motion = useRef<BoardMotion | null>(null);
  if (!motion.current) motion.current = new BoardMotion();
  useLayoutEffect(() => { motion.current!.layout(); });
  useEffect(() => {
    const resize = () => motion.current!.layout();
    window.addEventListener("resize", resize);
    return () => { window.removeEventListener("resize", resize); motion.current!.dispose(); };
  }, []);
  const detailPanel = useRef<HTMLElement>(null);
  const detailContent = useRef<HTMLDivElement>(null);
  const [detailActivation, setDetailActivation] = useState(0);
  // Keep the last editor mounted while dismissed so explicit-save drafts survive.
  const [detailDismissed, setDetailDismissed] = useState(false);
  const overviewDrafts = useRef(new Map<string, OverviewDraft>());
  const [overviewFailureID, setOverviewFailureID] = useState("");
  const [activeTasks,setActiveTasks]=useState<Card[]>([]);
  const tasks = activeTasks;
  const tasksRef=useRef(tasks);tasksRef.current=tasks;
  const acceptedCards=useRef(new Map<string,Card>());
  const [detail, setDetail] = useState<Task>();
  const setTasks=(value:Card[]|((current:Card[])=>Card[]))=>{
    const next=typeof value==="function"?value(tasksRef.current):value;
    const active = next.filter(card => card.column !== "done");
    tasksRef.current = active;
    setActiveTasks(active);
  };
  const acceptCard=(card:Card)=>{
    const previous=acceptedCards.current.get(card.id);
    const displayed=tasksRef.current.find(value=>value.id===card.id);
    if((previous&&previous.version>card.version)||(displayed&&displayed.version>card.version))return;
    acceptedCards.current.set(card.id,card);
    setTasks(current=>[...current.filter(value=>value.id!==card.id),card]);
  };
  const [selectedID, setSelectedID] = useState(
      () => new URLSearchParams(window.location.search).get("task") || "",
    ),
    [panel, setPanel] = useState<Panel>("details"),
    [tab, setTab] = useState<Tab>("overview");
  const [collapsed, setCollapsed] = useState(true),
    [query, setQuery] = useState(""),
    [error, setError] = useState(""),
    [info, setInfo] = useState("");
  const [inlineEdits, setInlineEdits] = useState(new Map<string, InlineEditLocation>());
  const onInlineEditing = useCallback((id: string, location: InlineEditLocation) => {
    setInlineEdits(previous => new Map(previous).set(id, location));
    return () => setInlineEdits(previous => {
      if (previous.get(id) !== location) return previous;
      const next = new Map(previous);
      next.delete(id);
      return next;
    });
  }, []);
  const [personalPRs, setPersonalPRs] = useState<PersonalBoard>(loadingPersonalBoard);
  const [movingPR, setMovingPR] = useState("");
  const [boardHistoryOpen, setBoardHistoryOpen] = useState(false);
  const boardHistoryTrigger = useRef<HTMLButtonElement>(null);
  const [processDialog, setProcessDialog] = useState<{ pr: string; action: PRProcessAction }>();
  const { collapsedSections, collapsed: collapsedPRs, toggleSection, toggleLane } = usePRBoardPreferences(personalPRs, getViewStorage);
  const lastLinkedIDs = useRef<string[]>([]);
  const [archiveOpen, setArchiveOpen] = useState(false);
  const boardMain = useRef<HTMLElement>(null);
  const archiveMain = useRef<HTMLElement>(null);
  const archiveButton = useRef<HTMLButtonElement>(null);
  const closeArchiveDetail = useRef<HTMLButtonElement>(null);
  const boardScroll = useRef<{ top: number; left: number; x: number; y: number } | undefined>(undefined);
  const archiveDetailOrigin = useRef<{ button: HTMLButtonElement; x: number; y: number } | undefined>(undefined);
  useLayoutEffect(() => {
    if (archiveOpen) {
      archiveMain.current?.focus({ preventScroll: true });
      if (window.scrollX || window.scrollY) window.scrollTo(0, 0);
    } else if (boardScroll.current && boardMain.current) {
      const { top, left, x, y } = boardScroll.current;
      boardMain.current.scrollTop = top;
      boardMain.current.scrollLeft = left;
      archiveButton.current?.focus({ preventScroll: true });
      if (window.scrollX !== x || window.scrollY !== y) window.scrollTo(x, y);
      boardScroll.current = undefined;
    }
  }, [archiveOpen]);
  const [activationRequested, setActivationRequested] = useState(false);
  const [connection, setConnection] = useState<"connecting" | "connected" | "reconnecting">("connecting");
  const [cardsSyncIssue, setCardsSyncIssue] = useState("");
  const [busy, setBusy] = useState(false);
  const [drag, setDrag] = useState<string | null>(null);
  const [insertion, setInsertion] = useState<DropPosition | null>(null);
  const [savingID, setSavingID] = useState("");
  const dragRef = useRef<string | null>(null),
    pendingMove = useRef(false),
    queuedRefresh = useRef(false),
    cancelledDrag = useRef(false);
  const refreshID = useRef(0),
    mounted = useRef(true);
  const refresh = useCallback(async () => {
    if (dragRef.current || pendingMove.current) {
      queuedRefresh.current = true;
      return;
    }
    queuedRefresh.current = false;
    const id = ++refreshID.current;
    const prs = api<PersonalBoard>(personalPRSnapshotPath(getViewStorage)).catch(() => null);
    try {
      const [next, snapshot] = await Promise.all([api<Card[]>("/v1/task-cards"), prs]);
      if (mounted.current && id === refreshID.current) {
        if (dragRef.current || pendingMove.current) {
          queuedRefresh.current = true;
          return;
        }
        if (snapshot?.outgoing && snapshot?.assigned) {
          setPersonalPRs(previous => acceptPersonalBoard(previous, snapshot));
        } else {
          setPersonalPRs(previous => acceptPersonalBoard(previous, {
            ...previous,
            outgoing: { items: [], status: "error" },
            assigned: { items: [], status: "error" },
          }));
        }
        const latest = new Map(next.map(card => [card.id, card]));
        for (const [key, owned] of acceptedCards.current) {
          const observed = latest.get(key);
          if (observed && observed.version >= owned.version || !observed && owned.column === "done") {
            acceptedCards.current.delete(key);
          } else if (observed) {
            latest.set(key, owned);
          }
        }
        setTasks([...latest.values()]);
        setCardsSyncIssue("");
      }
    } catch (e) {
      if (mounted.current && id === refreshID.current) {
        setCardsSyncIssue(`Could not refresh task cards. ${(e as Error).message}`);
      }
    }
  }, [getViewStorage]);
  useEffect(() => {
    mounted.current = true;
    void refresh();
    const stream = new EventSource("/v1/task-events");
    stream.addEventListener("invalidate", () => {
      setConnection("connected");
      void refresh();
      setDetailRevision((n) => n + 1);
    });
    stream.onopen = () => {
      setConnection("connected");
      void refresh();
      setDetailRevision((n) => n + 1);
    };
    stream.onerror = () => { setConnection("reconnecting"); };
    const focus = () => { void refresh(); setDetailRevision((n) => n + 1); };
    const onVisible = () => { if (document.visibilityState === "visible") focus(); };
    window.addEventListener("focus", focus);
    document.addEventListener("visibilitychange", onVisible);
    const reconcile = window.setInterval(() => { void refresh(); setDetailRevision((n) => n + 1); }, 30000);
    return () => {
      mounted.current = false;
      stream.close();
      window.clearInterval(reconcile);
      window.removeEventListener("focus", focus);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [refresh]);
  const clearDrag = (reconcile = true) => {
    dragRef.current = null;
    setDrag(null);
    setInsertion(null);
    if (reconcile && queuedRefresh.current) void refresh();
  };
  const listedCard = tasks.find(task => task.id === selectedID);
  const selectedCard = detail?.id === selectedID && (!listedCard || detail.version > listedCard.version)
    ? compactTask(detail) : listedCard;
  const detailVisible = panel !== "details" || (!detailDismissed && !!selectedID);
  const detailPresent = useDetailPresence(detailContent, detailVisible, `${panel}:${selectedID}:${detailActivation}`);
  useLayoutEffect(() => {
    if (!archiveOpen || !detailVisible || !detailPresent) return;
    const close = closeArchiveDetail.current;
    close?.focus({ preventScroll: true });
    if (window.matchMedia?.("(max-width: 720px)").matches) close?.scrollIntoView({ block: "start" });
  }, [archiveOpen, detailActivation, detailVisible, detailPresent]);
  const visibleSelection = panel === "details" && !detailDismissed ? selectedID : "";
  const [detailError, setDetailError] = useState("");
  const [detailRevision, setDetailRevision] = useState(0);
  const [manualDetailRevision,setManualDetailRevision]=useState(0);
  const effectiveDetailRevision=selectedCard?.column==="done"?manualDetailRevision+detailActivation:detailRevision+manualDetailRevision+detailActivation;
  const detailID = useRef(0);
  const latestSelectedCard = useRef(selectedCard);
  latestSelectedCard.current = selectedCard;
  const latestDetail = useRef(detail);
  latestDetail.current = detail;
  useEffect(() => {
    if (detail) overviewDrafts.current.get(detail.id)?.receive(detail);
    for (const draft of overviewDrafts.current.values()) {
      draft.busy = busy;
      if (!busy) void draft.flush();
    }
  }, [busy, detail]);
  const detailVersion = useRef(0);
  const consumedDetailRevision = useRef(-1);
  const consumedExplicitDetailRevision=useRef(-1);
  const explicitDetailRevision=manualDetailRevision+detailActivation;
  const detailSelection = useRef(selectedID);
  if (detailSelection.current !== selectedID) {
    detailSelection.current = selectedID;
    detailVersion.current = 0;
  }
  const selected = detail?.id === selectedID ? detail : undefined;
  useEffect(() => {
    const request = ++detailID.current;
    if (panel !== "details" || detailDismissed || !selectedID) return;
    if (detail?.id === selectedID && (!selectedCard || detailVersion.current === selectedCard.version) && (selectedCard?.column==="done"?consumedExplicitDetailRevision.current===explicitDetailRevision:consumedDetailRevision.current===effectiveDetailRevision)) return;
    consumedDetailRevision.current = effectiveDetailRevision;
    consumedExplicitDetailRevision.current=explicitDetailRevision;
    setDetailError("");
    api<Task>(`/v1/tasks/${selectedID}`).then((task) => {
      if (mounted.current && request === detailID.current && task.version >= Math.max(detailVersion.current, latestSelectedCard.current?.version || 0)) { detailVersion.current = task.version; setDetail(task); }
    }).catch((e) => { if (mounted.current && request === detailID.current) setDetailError(e.message); });
    return () => { ++detailID.current; };
  }, [selectedID, selectedCard?.version, panel, detailDismissed, effectiveDetailRevision,explicitDetailRevision]);
  const sectionSettingsTrigger = useRef<HTMLButtonElement | null>(null);
  const dismissDetails = useCallback((restoreArchivePosition = true) => {
    if (panel !== "details" || detailDismissed || !selectedID) return;
    const focused = document.activeElement;
    if (focused instanceof HTMLElement && detailPanel.current?.contains(focused)) focused.blur();
    sectionSettingsTrigger.current?.focus({preventScroll: true});
    sectionSettingsTrigger.current = null;
    const origin = archiveDetailOrigin.current;
    archiveDetailOrigin.current = undefined;
    if (restoreArchivePosition && origin) {
      (origin.button.isConnected ? origin.button : archiveMain.current)?.focus({ preventScroll: true });
      if (window.scrollX !== origin.x || window.scrollY !== origin.y) window.scrollTo(origin.x, origin.y);
    }
    setDetailDismissed(true);
    setInfo("");
    setActivationRequested(false);
    const url = new URL(window.location.href);
    url.searchParams.delete("task");
    window.history.replaceState(null, "", url);
  }, [panel, detailDismissed, selectedID]);
  useEffect(() => {
    let overlayEscape: KeyboardEvent | undefined;
    const rememberOverlayEscape = (event: KeyboardEvent) => {
      // Gravity can close its popup before the same key reaches the window in bubbling.
      if (event.key === "Escape" && event.target instanceof Element &&
        event.target.closest('[role="combobox"][aria-expanded="true"], .pr-actions-trigger[aria-expanded="true"], [role="menu"], .board-select-popup, .board-modal, .board-sync-status[aria-describedby]')) {
        overlayEscape = event;
      }
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing || e.repeat || e.defaultPrevented || e === overlayEscape) return;
      if (dragRef.current) {
        cancelledDrag.current = true;
        if (!motion.current!.cancel()) clearDrag();
        return;
      }
      dismissDetails();
    };
    const outsidePointerDown = (e: PointerEvent) => {
      if (e.button !== 0 || dragRef.current || !(e.target instanceof Node)) return;
      // Selecting another card/source replaces the view directly, without an
      // empty-panel flash between pointerdown and click (or during a drag).
      if (e.target instanceof Element && e.target.closest(".task-card, .row-title-actions, .done-archive-row, .source-item, .linked-pr-row, .board-section-heading, .pr-lane[data-expanded] > .pr-lane-heading, .pr-actions-trigger, [role='menu'], .board-select-popup, .board-modal, .board-sync-status, .board-sync-tooltip, [aria-haspopup='dialog']")) return;
      if (!detailPanel.current?.contains(e.target)) dismissDetails(false);
    };
    window.addEventListener("keydown", rememberOverlayEscape, true);
    window.addEventListener("keydown", escape);
    window.addEventListener("pointerdown", outsidePointerDown, true);
    return () => {
      window.removeEventListener("keydown", rememberOverlayEscape, true);
      window.removeEventListener("keydown", escape);
      window.removeEventListener("pointerdown", outsidePointerDown, true);
    };
  }, [dismissDetails, refresh]);
  const select = (task: Pick<Card, "id">, settingsTrigger?: HTMLButtonElement, initialTab?: Tab) => {
    archiveDetailOrigin.current = undefined;
    sectionSettingsTrigger.current = settingsTrigger || null;
    setDetailActivation(value => value + 1);
    detailVersion.current = 0;
    setSelectedID(task.id);
    setPanel("details");
    if (initialTab || !detailDismissed || task.id !== selectedID) setTab(initialTab ?? "overview");
    setDetailDismissed(false);
    setInfo("");
    setActivationRequested(false);
    const url = new URL(window.location.href);
    url.searchParams.set("task", task.id);
    window.history.replaceState(null, "", url);
  };
  const approveLaunch = async (taskID: string, requestID: string) => {
    try {
      await api(`/v1/tasks/${encodeURIComponent(taskID)}/approve-launch`, "POST", { request_id: requestID });
    } finally {
      setDetailRevision(value => value + 1);
      await refresh();
    }
  };
  const openArchive = () => {
    if (dragRef.current || pendingMove.current || !boardMain.current) return;
    boardScroll.current = {
      top: boardMain.current.scrollTop, left: boardMain.current.scrollLeft,
      x: window.scrollX, y: window.scrollY,
    };
    setArchiveOpen(true);
  };
  const [newTaskPR, setNewTaskPR] = useState("");
  const open = (next: Panel, pr = "") => {
    setNewTaskPR(pr);
    setPanel(next);
    setActivationRequested(false);
    setInfo("");
    setError("");
  };
  const mutate = async <T,>(
    path: string,
    method: string,
    body: unknown,
    background = false,
  ): Promise<T> => {
    if (!background) setBusy(true);
    setError("");
    try {
      const taskID = path.match(/^\/v1\/tasks\/([^/]+)/)?.[1];
      const draft = taskID ? overviewDrafts.current.get(taskID) : undefined;
      if (!background && draft && body && typeof body === "object" && "expected_version" in body) {
        await draft.settle();
        body = draft.rebase(body as Record<string, unknown>, method === "PATCH");
      }
      const result = await api<T>(path, method, body);
      if(result&&typeof result==="object"&&"id" in result&&"column" in result&&!("config" in result))acceptCard(result as unknown as Card);
      if (result && typeof result === "object" && "config" in result) {
        const saved = result as unknown as Task;
        acceptCard(compactTask(saved));
        overviewDrafts.current.get(saved.id)?.receive(saved);
        setDetail((old) => old?.id === saved.id && old.version <= saved.version ? saved : old);
        if (detailSelection.current === saved.id) detailVersion.current = saved.version;
      }
      await refresh();
      return result;
    } catch (e) {
      setError(
        e instanceof APIError && e.status === 409
          ? "This card changed. Refresh and retry your edit."
          : (e as Error).message,
      );
      if (e instanceof APIError && e.status === 409) void refresh();
      throw e;
    } finally {
      if (!background) setBusy(false);
    }
  };
  const saveCardPriority = async (task: Card, priority: Priority) => {
    if (busy || pendingMove.current || dragRef.current) return;
    setBusy(true);
    setError("");
    try {
      const draft = overviewDrafts.current.get(task.id);
      await draft?.settle();
      const expectedVersion = (draft?.rebase({ expected_version: task.version }).expected_version as number | undefined) ?? task.version;
      const saved = await api<Card>(`/v1/tasks/${task.id}/priority`, "POST", {
        expected_version: expectedVersion, priority,
      });
      if (!mounted.current) return;
      // A compact reply may advance details only for the exact edit we own.
      // It cannot certify settings we have never loaded at this version.
      const knownSettings = latestDetail.current?.id === saved.id &&
        latestDetail.current.version === expectedVersion &&
        saved.version === expectedVersion + 1 && saved.priority === priority;
      if (draft && draft.baseline.version === expectedVersion && saved.version === expectedVersion + 1 && saved.priority === priority) {
        draft.receive({ ...draft.baseline, priority: saved.priority, version: saved.version, updated_at: saved.updated_at, done_at: saved.done_at });
      }
      if (detailSelection.current === saved.id && knownSettings) detailVersion.current = saved.version;
      setDetail(old => {
        if (old?.id !== saved.id || old.version !== expectedVersion ||
          saved.version !== expectedVersion + 1 || saved.priority !== priority) return old;
        return { ...old, priority: saved.priority, version: saved.version, updated_at: saved.updated_at, done_at: saved.done_at };
      });
      acceptCard(saved);
      await refresh();
    } catch (err) {
      if (err instanceof APIError && err.status === 409) void refresh();
      throw err;
    } finally { if (mounted.current) setBusy(false); }
  };
  const saveTicket = async (task: Card | Task, ticketURL: string, expectedVersion: number): Promise<Card> => {
    if (busy || pendingMove.current || dragRef.current) throw new Error("Another edit is being saved. Try again.");
    setBusy(true);
    setError("");
    try {
      const draft = overviewDrafts.current.get(task.id);
      await draft?.settle();
      expectedVersion = (draft?.rebase({ expected_version: expectedVersion }).expected_version as number | undefined) ?? expectedVersion;
      const saved = await api<Card>(`/v1/tasks/${task.id}/ticket`, "POST", {
        expected_version: expectedVersion, ticket_url: ticketURL,
      });
      if (!mounted.current) return saved;
      const changed = {
        ticket_url: saved.ticket_url, linked_pr_id: saved.linked_pr_id, pr_status: saved.pr_status,
        version: saved.version, updated_at: saved.updated_at, done_at: saved.done_at,
      };
      const knownSettings = latestDetail.current?.id === saved.id &&
        latestDetail.current.version === expectedVersion &&
        saved.version === expectedVersion + 1 && (saved.ticket_url || "") === ticketURL;
      if (draft && draft.baseline.version === expectedVersion && saved.version === expectedVersion + 1 && (saved.ticket_url || "") === ticketURL) {
        draft.receive({ ...draft.baseline, ...changed });
      }
      if (detailSelection.current === saved.id && knownSettings) detailVersion.current = saved.version;
      setDetail(old => {
        if (old?.id !== saved.id || old.version !== expectedVersion ||
          saved.version !== expectedVersion + 1 || (saved.ticket_url || "") !== ticketURL) return old;
        return { ...old, ...changed };
      });
      acceptCard(saved);
      await refresh();
      return saved;
    } catch (err) {
      if (err instanceof APIError && err.status === 409) void refresh();
      throw err;
    } finally { if (mounted.current) setBusy(false); }
  };
  const savePR = async (task: Task, sourceURL: string, expectedVersion: number): Promise<Task | Card> => {
    if (busy || pendingMove.current || dragRef.current) throw new Error("Another edit is being saved. Try again.");
    setBusy(true);
    setError("");
    try {
      const draft = overviewDrafts.current.get(task.id);
      await draft?.settle();
      expectedVersion = (draft?.rebase({ expected_version: expectedVersion }).expected_version as number | undefined) ?? expectedVersion;
      if (task.card_type !== "pr") {
        const saved = await api<Card>(`/v1/tasks/${task.id}/pr-link`, "POST", { expected_version: expectedVersion, pr: sourceURL });
        if (!mounted.current) return saved;
        const agreed = (saved.linked_pr_id || "") === (arcanumReviewLink(sourceURL)?.id || "");
        if (agreed && (saved.version === expectedVersion || saved.version === expectedVersion + 1)) {
          const changed = { linked_pr_id: saved.linked_pr_id, pr_status: saved.pr_status, version: saved.version, updated_at: saved.updated_at };
          if (draft?.baseline.version === expectedVersion) draft.receive({ ...draft.baseline, ...changed });
          if (detailSelection.current === saved.id && detailVersion.current === expectedVersion) detailVersion.current = saved.version;
          setDetail(old => old?.id === saved.id && old.version === expectedVersion ? { ...old, ...changed } : old);
        }
        acceptCard(saved);
        await refresh();
        return saved;
      }
      // Compact cards omit settings. Fetch the exact version before composing
      // the existing PATCH, so a PR edit cannot replace unseen task settings.
      const current = await api<Task>(`/v1/tasks/${task.id}`);
      if (current.version !== expectedVersion) throw new APIError(409, "This card changed. Reload latest PR before saving; your draft is preserved.");
      const saved = await api<Task>(`/v1/tasks/${task.id}`, "PATCH", {
        expected_version: expectedVersion, title: current.title, description: current.description,
        config: current.config, source_url: sourceURL,
      });
      if (!mounted.current) return saved;
      draft?.receive(saved);
      setDetail(old => old?.id === saved.id && old.version <= saved.version ? saved : old);
      if (detailSelection.current === saved.id) detailVersion.current = saved.version;
      acceptCard(compactTask(saved, activeTasks.find(card => card.id === saved.id)?.polling?.rules));
      await refresh();
      return saved;
    } catch (err) {
      if (err instanceof APIError && err.status === 409) void refresh();
      throw err;
    } finally { if (mounted.current) setBusy(false); }
  };
  const move = async (task: Card, column: Column, beforeID?: string) => {
    if (pendingMove.current || busy || (column === "done" && task.column === "done")) return;
    if (column === "polling" && task.column !== column) {
      const problem = task.polling ? task.polling.problem : pollingProblem();
      if (problem) {
        setSelectedID(task.id);
        setDetailDismissed(false);
        setPanel("details");
        setTab("polling");
        setActivationRequested(true);
        setInfo(problem);
        if (queuedRefresh.current) void refresh();
        return;
      }
    }
    const previous = tasks;
    pendingMove.current = true;
    ++refreshID.current; // Retire snapshots started before the optimistic move.
    setSavingID(task.id);
    setBusy(true);
    setError("");
    setTasks(placeTask(tasks, task, column, beforeID));
    try {
      const draft = overviewDrafts.current.get(task.id);
      await draft?.settle();
      const expectedVersion = (draft?.rebase({ expected_version: task.version }).expected_version as number | undefined) ?? task.version;
      const sameColumn = task.column === column;
      const response = await api<Task | Card>(`/v1/tasks/${task.id}/${sameColumn ? "reorder" : "move"}`, "POST", {
        expected_version: expectedVersion,
        column,
        ...(beforeID === undefined ? { keep_position: true } : { before_task_id: beforeID }),
      });
      if (!mounted.current) return;
      const saved = "config" in response ? compactTask(response, task.polling?.rules) : response;
      acceptedCards.current.set(saved.id,saved);
      // Compact ordering replies can advance the editable version only when
      // the loaded settings are exactly the version this command reordered.
      const knownSettings = latestDetail.current?.id === saved.id &&
        latestDetail.current.version === expectedVersion && saved.version === expectedVersion + 1;
      if (draft) {
        if ("config" in response) draft.receive(response);
        else if (draft.baseline.version === expectedVersion && saved.version === expectedVersion + 1) {
          draft.receive({ ...draft.baseline, position: saved.position, column: saved.column, version: saved.version, updated_at: saved.updated_at, done_at: saved.done_at });
        }
      }
      if (detailSelection.current === saved.id && ("config" in response || knownSettings)) {
        detailVersion.current = saved.version;
      }
      setDetail((old) => {
        if (old?.id !== saved.id || old.version > saved.version) return old;
        if ("config" in response) return response;
        if (old.version !== expectedVersion || saved.version !== expectedVersion + 1) return old;
        return { ...old, position: saved.position, column: saved.column, version: saved.version, updated_at: saved.updated_at, done_at: saved.done_at };
      });
      setTasks(current => {
        const visible = current.find(card => card.id === saved.id);
        // Keep the optimistic ordering until a complete snapshot replaces it.
        const card = visible?.column === saved.column ? { ...saved, position: visible.position } : saved;
        return [...current.filter(task => task.id !== saved.id), card];
      });
      setInfo("");
    } catch (e) {
      if (!mounted.current) return;
      setTasks(previous);
      setError(e instanceof APIError && e.status === 409
        ? "This card or its position changed. The board is refreshing; retry your move."
        : `Position was not saved: ${(e as Error).message}`);
      if (task.column === "done" && selectedID === task.id && e instanceof APIError && e.status === 409) {
        setManualDetailRevision(revision => revision + 1);
      }
      if (column === "polling" && e instanceof APIError && e.status === 400) {
        setSelectedID(task.id);
        setDetailDismissed(false);
        setPanel("details");
        setTab("polling");
        setActivationRequested(true);
        setInfo(e.message);
      }
    } finally {
      pendingMove.current = false;
      ++refreshID.current;
      if (mounted.current) {
        setSavingID("");
        setBusy(false);
        // Save settles from its response; reconciliation runs independently.
        void refresh();
      }
    }
  };
  const insertionAt = (element: HTMLElement, y: number): DropPosition | null => {
    const moving = tasks.find(task => task.id === dragRef.current);
    const lane = element.dataset.lane;
    if (!moving || activeLaneFor(moving) !== lane) return null;
    const candidates = Array.from(element.querySelectorAll<HTMLElement>("[data-task-id]"))
      .filter((card) => card.dataset.taskId !== dragRef.current);
    const before = candidates.find((card) => {
      const rect = motion.current!.layoutRect(card.closest<HTMLElement>(".card-with-link") || card);
      return y < rect.top + rect.height / 2;
    });
    return { column: moving.column, beforeID: before?.dataset.taskId || "", lane };
  };
  const finishDrag = (target: DropPosition | null) => {
    const task = tasks.find(t => t.id === dragRef.current);
    clearDrag(false);
    const original = cardsInLane(task?.id).slice().sort(compareTasks);
    const next = original[original.findIndex(t => t.id === task?.id) + 1]?.id || "";
    if (task && target && !(task.column === target.column && next === target.beforeID)) {
      void move(task, target.column, task.column === target.column ? target.beforeID : undefined);
    } else if (queuedRefresh.current) void refresh();
  };
  const drop = (e: React.DragEvent<HTMLElement>) => {
    e.preventDefault();
    if (cancelledDrag.current || pendingMove.current || !dragRef.current) return;
    const preview = insertion && !insertion.toolbar && insertion.lane === e.currentTarget.dataset.lane;
    finishDrag(preview ? insertion : insertionAt(e.currentTarget, e.clientY));
  };
  const created = (task: Task) => {
    setDetailDismissed(false);
    const url = new URL(window.location.href);
    url.searchParams.set("task", task.id);
    window.history.replaceState(null, "", url);
    detailVersion.current = 0;
    setSelectedID(task.id);
    setPanel("details");
    setTab("overview");
    setInfo(
      isSource(task)
        ? "Source created."
        : task.thread_id ? "Opened linked card." : "Task created.",
    );
  };
  const searchText = query.trim().toLowerCase();
  const searchPR = arcanumReviewLink(query.trim());
  const searchNeedle = searchPR?.id || (/^#[1-9]\d*$/.test(searchText) ? searchText.slice(1) : searchText);
  const sources = tasks.filter(isSource);
  const feedbackSource = sources.find(source => source.source_key === "source:arcanum_changes" && source.polling?.type === "pr_changes_source");
  const reviewSource = sources.find(source => source.source_key === "source:arcanum_review" && source.polling?.type === "pr_review_source");
  const sidebarSources = sources.filter(source => source !== feedbackSource && source !== reviewSource);
  const layout = personalBoardLayout(personalPRs, collapsedSections, activeTasks.filter(t => !isSource(t)), searchNeedle, inlineEdits);
  useLayoutEffect(() => {
    if (layout.groups.linked.length) lastLinkedIDs.current = layout.groups.linked.map(({ pr }) => pr.id);
  }, [layout.groups.linked]);
  const activeLaneFor = (card: Card) => layout.laneByCard.get(card.id);
  const cardsInLane = (cardID?: string) => {
    const lane = cardID && layout.laneByCard.get(cardID);
    return (lane ? layout.lanes.find(group => group.pr.id === lane)!.cards : layout.loose).filter(card => card.column !== "done");
  };
  const movingCard = drag ? tasks.find(task => task.id === drag) : undefined;
  const beginDrag = (id: string) => {
    const task = cardsInLane(id).find(card => card.id === id);
    if (!task || busy) return false;
    cancelledDrag.current = false;
    dragRef.current = id;
    queuedRefresh.current = true;
    ++refreshID.current;
    setDrag(id);
    setInsertion(null);
    return true;
  };
  motion.current.callbacks = {
    start: beginDrag,
    over: insertionAt,
    target: target => setInsertion(old => old?.column === target?.column && old?.beforeID === target?.beforeID && old?.lane === target?.lane && old?.toolbar === target?.toolbar ? old : target),
    drop: finishDrag,
  };
  const selectedSourceKind = selected ? taskSourceKind(selected, sources.find(source => source.id === selected.source_task_id)) : undefined;
  const renderColumns = (cards: Card[], lane?: string, section?: BoardSectionID, roles?: string, pausedWatches?: ReadonlyMap<string, string>) => {
    const list = [...cards].sort(compareTasks);
    const placeholder = drag && insertion && insertion.column !== "done" && !insertion.toolbar && insertion.lane === lane ? (
      <div
        className="drop-placeholder"
        role="status"
        aria-label="Drop task here"
      />
    ) : null;
    return (
      <div className={`board-columns row-list${lane ? " pr-lane-columns" : ""} done-hidden`}>
        <section
          className="column active"
          data-task-list="active"
          data-lane={lane}
          aria-label="Active tasks"
          onDragOver={(e) => {
            if (!dragRef.current || pendingMove.current) return;
            const target = insertionAt(e.currentTarget, e.clientY);
            if (!target) return;
            e.preventDefault();
            e.dataTransfer.dropEffect = "move";
            setInsertion(target);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setInsertion(null);
          }}
          onDrop={drop}
        >
          <div className="column-cards">
            {list.map(task => (
            <div key={task.id} className={`card-slot${drag === task.id ? " drag-origin" : ""}`}>
              {insertion?.beforeID === task.id && placeholder}
              <TaskCard
                task={task}
                onMove={column => void move(task, column)}
                pausedWatch={pausedWatches?.has(task.id)}
                boardLane={lane}
                boardSection={section}
                boardRoles={roles}
                onInlineEditing={onInlineEditing}
                sourceKind={taskSourceKind(task, sources.find(s => s.id === task.source_task_id))}
                selected={visibleSelection === task.id}
                grabbed={drag === task.id}
                saving={savingID === task.id}
                disabled={busy}
                onSelect={() => select(task)}
                onApprove={id => approveLaunch(task.id, id)}
                onOpenLaunches={() => select(task, undefined, "overview")}
                controlsDisabled={busy || !!drag}
                onPriority={(priority) => saveCardPriority(task, priority)}
                onTicket={(url, version) => saveTicket(task, url, version)}
                onLink={(thread_id, expected_version) => mutate<Task>(`/v1/tasks/${task.id}/chat`, "POST", { expected_version, thread_id })}
                onPointerDown={e => motion.current!.pointerDown(e.nativeEvent, task.id, e.currentTarget, busy)}
                onDragStart={e => {
                  if (busy) { e.preventDefault(); return; }
                  beginDrag(task.id);
                }}
                onDragEnd={() => clearDrag()}
              />
            </div>
            ))}
            {insertion?.beforeID === "" && placeholder}
          </div>
        </section>
      </div>
    );
  };
  const renderPRLane = (section: Exclude<BoardSectionID, "unlinked">, { pr, roles, cards, pausedWatches }: typeof layout.lanes[number]) => {
    const canMove = isClosedPR(pr.lifecycle) && activeTasks.some(card => effectivePRID(card) === pr.id && !isSource(card) && (pr.lifecycle !== "merged" || (card.polling?.type !== "release_prod" && !card.polling?.rules?.some(rule => rule.type === "release_prod"))));
    const onMoveDone = canMove ? () => setMovingPR(pr.id) : undefined;
    const folded = collapsedPRs.has(pr.id);
    const bodyID = `pr-lane-${section}-${pr.id}-body`;
    const disclosure = cards.length ? { expanded: !folded, controls: bodyID, toggle: () => toggleLane(pr.id) } : undefined;
    const content = <div className="pr-lane" data-expanded={disclosure?.expanded}>
      <PRLaneHeader pr={pr} roles={roles} section={section} pausedWatches={pausedWatches} disclosure={disclosure}
        polled={layout.polledPRs.has(pr.id)} onMoveDone={onMoveDone} busy={busy || !!drag}
        actions={<PRActionMenu pr={pr.id} disabled={busy || !!drag} loadProcesses={listPRProcesses}
          onRun={process => setProcessDialog({ pr: pr.id, action: { kind: "run", process } })}
          onConfigure={catalog => setProcessDialog({ pr: pr.id, action: { kind: "configure", catalog } })}
          onAddTask={() => open("new-task", pr.id)} />} />
      {disclosure && <div className="pr-lane-disclosure" id={bodyID} inert={folded} aria-hidden={folded || undefined}>
        <div className="pr-lane-body">
          {renderColumns(cards, pr.id, section, [...roles].join(","), pausedWatches)}
        </div>
      </div>}
    </div>;
    return { id: pr.id, content };
  };
  const groupsByRelease = new Map<string, typeof layout.lanes>();
  for (const lane of layout.groups.releases) {
    const release = lane.pr.release!;
    const group = groupsByRelease.get(release.key) || [];
    group.push(lane);
    groupsByRelease.set(release.key, group);
  }
  const renderSection = (id: BoardSectionID) => {
    const source = id === "outgoing" ? feedbackSource : id === "assigned" ? reviewSource : undefined;
    return <BoardSection id={id}
    settings={source && { label: id === "outgoing" ? "Configure PR feedback" : "Configure PR review", open: trigger => select(source, trigger) }}
    pausedWatch={(id === "assigned" || id === "outgoing") && layout.pausedSections[id]}
    count={layout.counts[id]} notice={personalListNotice(personalPRs, id)}
    collapsed={collapsedSections.has(id)} disabled={!!drag} onToggle={() => {
      if (!dragRef.current) toggleSection(id);
    }}>
    {id === "unlinked" ? <div className="pr-lane-body">{renderColumns(layout.loose, undefined, id)}</div>
      : id === "releases" ? <div className="release-groups">
        {[...groupsByRelease].map(([key, lanes]) => {
          const release = lanes[0].pr.release!;
          return <section key={key} className="release-group">
            <ReleaseGroupHeader release={release} polled={layout.polledReleases.has(key)} />
            <BoardLanes lanes={lanes.map(lane => renderPRLane(id, lane))} moved={prID => layout.sectionsByPR.has(prID)} />
          </section>;
        })}
      </div> : <BoardLanes lanes={layout.groups[id].map(lane => renderPRLane(id, lane))} moved={prID => layout.sectionsByPR.has(prID)} />}
  </BoardSection>;
  };
  const linkedMoved = lastLinkedIDs.current.some(id => {
    const section = layout.sectionsByPR.get(id);
    return section && section !== "linked";
  });
  const syncIssues = new Set<string>();
  if (connection === "reconnecting") syncIssues.add("Reconnecting to the live board.");
  if (cardsSyncIssue) syncIssues.add(cardsSyncIssue);
  for (const lane of ["outgoing", "assigned"] as const) {
    const { status } = personalPRs[lane];
    const name = lane === "outgoing" ? "Outgoing" : "Assigned";
    if (status === "error") syncIssues.add(`${name} PR list is unavailable.`);
    if (status === "stale") syncIssues.add(`${name} PR list could not be refreshed. Showing the last known list.`);
  }
  if (personalPRs.ticket_match_notice) syncIssues.add(personalPRs.ticket_match_notice);
  for (const pr of personalPRs.linked ?? []) {
    if (pr.release_error) syncIssues.add(pr.release_error);
  }
  const boardError = error && (
    <Feedback className="board-notice" actions={<>
      {overviewFailureID && overviewDrafts.current.get(overviewFailureID)?.failed && overviewFailureID !== visibleSelection && <Button type="button" onClick={() => {
        const failedTask = tasks.find(task => task.id === overviewFailureID);
        if (failedTask) select(failedTask);
      }}>Open failed task</Button>}
      <Button type="button" onClick={() => void refresh()}>Refresh</Button>
    </>}>{error}</Feedback>
  );
  return (
    <div className={`app ${collapsed ? "sources-collapsed" : ""}`}>
      <header className="app-header">
        <BoardBrand connected={connection === "connected"} issues={[...syncIssues]} />
        <Button type="button" view="action" onClick={() => open("new-task")}>
          ＋ New task
        </Button>
        <Button ref={boardHistoryTrigger} type="button" aria-haspopup="dialog" onClick={() => setBoardHistoryOpen(true)}>Board history</Button>
        <div className="header-board-tools">
          {archiveOpen ? <Button type="button" onClick={() => {
            dismissDetails(false);
            setArchiveOpen(false);
          }}>Back to board</Button> : <Button ref={archiveButton} type="button"
            className={`done-toggle${drag ? " done-drop-target" : ""}${insertion?.column === "done" ? " drop-active" : ""}`}
            data-drop-status={drag ? "done" : undefined}
            aria-label={drag ? "Drop task in Done" : undefined}
            onDragOver={event => {
              if (!dragRef.current || pendingMove.current) return;
              event.preventDefault();
              event.dataTransfer.dropEffect = "move";
              setInsertion({ column: "done", beforeID: "", toolbar: true });
            }}
            onDragLeave={event => {
              if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setInsertion(null);
            }}
            onDrop={event => {
              event.preventDefault();
              if (dragRef.current && !cancelledDrag.current && !pendingMove.current) {
                finishDrag({ column: "done", beforeID: "", toolbar: true });
              }
            }}
            onClick={openArchive}>Done</Button>}
          {!archiveOpen && <div className="search">
            <BoardInput aria-label="Search tasks" placeholder="Find a task…"
              value={query} onChange={event => setQuery(event.target.value)} disabled={!!drag} hasClear />
            {movingCard && <div className="status-drop-targets" role="group" aria-label="Move task to status">
              {columns.filter(column => column !== "done" && column !== movingCard.column).map(column => {
                const target = { column, beforeID: "", lane: activeLaneFor(movingCard), toolbar: true };
                return <span key={column} data-drop-status={column} data-lane={target.lane}
                  className={insertion?.column === column && insertion.toolbar ? "drop-active" : undefined}
                  onDragOver={e => { e.preventDefault(); e.dataTransfer.dropEffect = "move"; setInsertion(target); }}
                  onDragLeave={() => setInsertion(null)}
                  onDrop={e => { e.preventDefault(); if (dragRef.current) finishDrag(target); }}>
                  {labels[column]}
                </span>;
              })}
            </div>}
          </div>}
        </div>
      </header>
      <aside className="sources">
        <div className="sources-heading">
          <h2>{collapsed ? "" : "Sources"}</h2>
          <Button type="button" view="flat"
            className="icon-button"
            aria-label={collapsed ? "Expand sources" : "Collapse sources"}
            onClick={() => setCollapsed(!collapsed)}
          >
            {collapsed ? "›" : "‹"}
          </Button>
        </div>
        <Button type="button" view="flat"
          className={`source-add${collapsed ? " icon-button" : ""}`}
          aria-label="Add source"
          onClick={() => open("new-source")}
        >
          {collapsed ? "＋" : "＋ Add source"}
        </Button>
        <div className="source-list">
          {sidebarSources.map((source) => {
            const status = source.column === "polling" ? "Polling" : `Paused · ${labels[source.column]}`;
            const kind = taskSourceKind(source);
            return <Button type="button" view="flat"
              key={source.id}
              className={`source-item ${visibleSelection === source.id ? "selected" : ""}`}
              aria-label={`${source.title} · ${status}`}
              title={`${source.title} · ${status}`}
              onClick={() => select(source)}
            >
              <span className="source-symbol">
                {kind ? <SourceIcon kind={kind} /> : source.polling?.type === "cron" ? <ScheduleIcon /> : "↗"}
              </span>
              {!collapsed && <span className="source-label"><strong>{source.title}</strong><small>{status}</small></span>}
              <i className={`source-dot ${source.column === "polling" ? "active" : ""}`} aria-hidden="true" />
            </Button>;
          })}
          {!collapsed && !sidebarSources.length && <p className="empty-sources">Connect a PR inbox or a schedule.</p>}
        </div>
      </aside>
      <main ref={boardMain} className="board" aria-label="Task board" hidden={archiveOpen} onClickCapture={e => {
        if (motion.current!.suppressClick(e.nativeEvent)) { e.preventDefault(); e.stopPropagation(); }
      }}>
        {boardError}
        {(personalPRs.releases_enabled || layout.counts.releases > 0) && renderSection("releases")}
        {renderSection("outgoing")}
        {renderSection("assigned")}
        {renderSection("unlinked")}
        <BoardLanes lanes={layout.counts.linked ? [{ id: "linked", content: renderSection("linked") }] : []}
          moved={() => linkedMoved} />
      </main>
      {archiveOpen && <main className="board done-archive-screen" aria-label="Done archive" tabIndex={-1} ref={archiveMain}>
        {boardError}
        <DoneArchive active={activeTasks} selectedID={visibleSelection} onOpen={(item, button) => {
          select(item);
          archiveDetailOrigin.current = { button, x: window.scrollX, y: window.scrollY };
        }} />
      </main>}
      {processDialog && <PRProcessDialog key={processDialog.pr} {...processDialog} onClose={() => setProcessDialog(undefined)} onOpenTask={async id => {
        const task = await api<Task>(`/v1/tasks/${id}`);
        const card = compactTask(task);
        if (task.column === "done") {
          select(card);
          setProcessDialog(undefined);
          return;
        }
        if (collapsedPRs.has(processDialog.pr)) toggleLane(processDialog.pr);
        const section = layout.sectionsByPR.get(processDialog.pr);
        if (section && collapsedSections.has(section)) toggleSection(section);
        setQuery(""); acceptCard(card); select(card); setProcessDialog(undefined); void refresh();
      }} />}
      {boardHistoryOpen && <BoardHistoryDialog onClose={() => {
        setBoardHistoryOpen(false);
        requestAnimationFrame(() => boardHistoryTrigger.current?.focus({ preventScroll: true }));
      }} onOpenTask={id => {
        setBoardHistoryOpen(false);
        select({ id }, undefined, "history");
      }} />}
      {movingPR && <PRDoneDialog key={movingPR} id={movingPR} onClose={() => setMovingPR("")}
        onConflict={() => void refresh()} onMoved={cards => {
          for (const card of cards) acceptCard(card);
          void refresh();
        }} />}
      <aside ref={detailPanel} className={`detail-panel${panel === "details" && (detailDismissed || !selectedCard) ? " detail-panel-empty" : ""}`} aria-label="Task details and settings" onKeyDown={(e) => {
        if (e.defaultPrevented || e.key !== "Enter" || !(e.metaKey || e.ctrlKey) || e.repeat || e.nativeEvent.isComposing) return;
        const target = e.target as HTMLElement;
        const formID = target.closest<HTMLElement>("[data-overview-form]")?.dataset.overviewForm;
        const form = formID ? document.getElementById(formID) as HTMLFormElement | null
          : target.closest("form") || (target instanceof HTMLTextAreaElement || target instanceof HTMLInputElement || target instanceof HTMLButtonElement ? target.form : null);
        if (!form) return;
        if (form.matches(".overview-form")) {
          e.preventDefault();
          form.requestSubmit();
          return;
        }
        if (busy) return;
        const submitter = form.querySelector<HTMLButtonElement>('button:not([type="button"]):not([type="reset"])');
        if (!submitter || submitter.disabled) return;
        e.preventDefault();
        form.requestSubmit(submitter);
      }}>
        {panel === "details" && !detailPresent && <DetailPlaceholder />}
        <div ref={detailContent} className="detail-content" hidden={!detailPresent} aria-hidden={!detailVisible} inert={!detailVisible}>
        {(panel !== "details" || (selected && isSource(selected))) && <div className="panel-header">
          {panel === "new-task" ? <h2>New task</h2> : <span className="eyebrow">
            {panel === "details" ? "SOURCE SETTINGS" : "NEW SOURCE"}
          </span>}
          {panel !== "details" && (
            <Button type="button" view="flat"
              className="icon-button"
              aria-label="Close editor"
              onClick={() => open("details")}
            >
              ×
            </Button>
          )}
        </div>}
        {panel === "details" && (selected?.column === "done" || archiveOpen && detailVisible) && <div className="panel-header">
          {selected?.column === "done" && <Button type="button" disabled={busy}
            onClick={() => setManualDetailRevision(n => n + 1)}>Reload details</Button>}
          {archiveOpen && <Button ref={closeArchiveDetail} type="button" onClick={() => dismissDetails()}>Close details</Button>}
        </div>}
        {panel === "details" && selected && detailError && (
          <div className="panel-body">
            <Feedback className="error-note" actions={<Button type="button" onClick={() => setManualDetailRevision((n) => n + 1)}>Retry details</Button>}>{detailError}</Feedback>
          </div>
        )}
        {panel === "details" && selectedID && !selected ? (
          <div className="panel-body"><h2>{selectedCard?.title || "Task details"}</h2>
            {detailError ? <Feedback className="error-note" actions={<Button type="button" onClick={() => setManualDetailRevision((n) => n + 1)}>Retry details</Button>}>{detailError}</Feedback> : <p role="status">Loading details…</p>}
          </div>
        ) : panel === "details" && selected && isSource(selected) ? (
          <>
            <div className="detail-heading">
              <h2>{selected.title}</h2>
            </div>
            <TabList className="tabs" value={tab === "history" ? "history" : "overview"} onUpdate={next => setTab(next as Tab)}>
              <GravityTab value="overview">Settings</GravityTab>
              <GravityTab value="history">History</GravityTab>
            </TabList>
            <div className="panel-body">
              <div hidden={tab === "history"}>
                <SourceEditor
                  key={selected.id}
                  task={selected}
                  busy={busy}
                  onSave={(p, _enabled, expectedVersion) => mutate<Task>(
                    `/v1/tasks/${selected.id}/polling`, "PUT", { expected_version: expectedVersion, polling: p },
                  )}
                  onToggle={(enabled, expectedVersion) => mutate<Task>(
                    `/v1/tasks/${selected.id}/move`, "POST", {
                      expected_version: expectedVersion,
                      column: enabled ? "polling" : "todo",
                      keep_position: true,
                    },
                  )}
                />
              </div>
              {tab === "history" && <History key={selected.id} task={selected} />}
            </div>
          </>
        ) : panel === "details" && selected ? (
          <TaskInspector key={selected.id} task={selected} sourceKind={selectedSourceKind} busy={busy} drag={!!drag}
            drafts={overviewDrafts.current} tab={tab} info={info} activationRequested={activationRequested}
            onFailure={message => {
              if (message) { setOverviewFailureID(selected.id); setError(`${selected.title}: ${message}`); }
              else {
                setOverviewFailureID(current => current === selected.id ? "" : current);
                setError(current => current.startsWith(`${selected.title}: `) ? "" : current);
              }
            }}
            onSaveOverview={input => mutate<Task>(`/v1/tasks/${selected.id}`, "PATCH", input, true)}
            onOpenReference={id => select({ id })}
            onApprove={id => approveLaunch(selected.id, id)}
            onTabChange={next => {
              setTab(next);
              setInfo("");
              setActivationRequested(false);
            }}
            onMove={column => void move(compactTask(selected, tasks.find(task => task.id === selected.id)?.polling?.rules), column)}
            onSavePR={(url, version) => savePR(selected, url, version)}
            onSavePolling={input => mutate<Task>(`/v1/tasks/${selected.id}`, "PATCH", input)}
            onActivate={async task => {
              const moved = await mutate<Task>(`/v1/tasks/${task.id}/move`, "POST", {
                expected_version: task.version, column: "polling", keep_position: true,
              });
              setActivationRequested(false);
              return moved;
            }}
            onLink={(thread_id, expected_version) => mutate<Task>(`/v1/tasks/${selected.id}/chat`, "POST", { expected_version, thread_id })} />
        ) : panel === "details" ? null : panel === "new-task" ? (
          <NewTask
            key={newTaskPR}
            linkedPR={newTaskPR}
            busy={busy}
            onSave={async (input) =>
              created(await mutate<Task>("/v1/tasks", "POST", input))
            }
          />
        ) : panel === "new-source" ? (
          <NewSource
            busy={busy}
            onSave={async (input) => {
              const task = await mutate<Task>("/v1/tasks", "POST", input);
              created(task);
              return task;
            }}
          />
        ) : null}
        </div>
      </aside>
    </div>
  );
}
export function TaskExecutionBadge({ task }: { task: Pick<Task, "execution"> }) {
  const label = executionLabel(task);
  return label ? <Label className={`execution ${label.toLowerCase()}`} size="s" theme={label === "Running" ? "info" : "normal"}>{label}</Label> : null;
}

export function TaskInspector({
  task, sourceKind, busy, drag, drafts, tab, info, activationRequested,
  onFailure, onSaveOverview, onTabChange, onOpenReference, onApprove, onMove, onSavePR, onSavePolling, onActivate, onLink,
}: {
  task: Task;
  sourceKind?: SourceKind;
  busy: boolean;
  drag?: boolean;
  drafts: Map<string, OverviewDraft>;
  tab: Tab;
  info?: string;
  activationRequested?: boolean;
  onFailure: (message: string) => void;
  onSaveOverview: (input: unknown) => Promise<Task>;
  onTabChange: (tab: Tab) => void;
  onOpenReference?: (id: string) => void;
  onApprove?: (id: string) => Promise<void>;
  onMove: (column: Column) => void;
  onSavePR: (url: string, version: number) => Promise<Task | Card>;
  onSavePolling: (input: unknown) => Promise<Task>;
  onActivate: (task: Task) => Promise<Task>;
  onLink: (threadID: string, version: number) => Promise<Task>;
}) {
  const pendingLaunches = task.requests.filter(r => task.source_key !== `manual_pr:${r.id}` &&
    (r.can_approve || ["starting", "outcome_unknown"].includes(r.status)));
  const waitingInCodex = executionLabel(task).startsWith("Waiting for ");
  return <OverviewForm task={task} busy={busy} drafts={drafts} onFailure={onFailure} onSave={onSaveOverview}>
    {({ title, priority, form, feedback, titleText }) => <>
      <div className="detail-heading">
        <h2 className={`detail-title${sourceKind ? " has-origin" : ""}`} aria-label={titleText}>
          {sourceKind && <SourceIcon kind={sourceKind} />}
          {tab === "overview" ? title : <span className="detail-title-text">{titleText}</span>}
        </h2>
        <div className="detail-badges">
          <StatusSelect className="column-select" label="Move task" value={task.column} disabled={busy}
            onChange={onMove} />
          <TaskExecutionBadge task={task} />
          {priority}
        </div>
      </div>
      <TabList className="tabs" value={tab} onUpdate={next => onTabChange(next as Tab)}>
        <GravityTab value="overview">Overview</GravityTab>
        <GravityTab value="polling">Polling</GravityTab>
        <GravityTab value="history">History</GravityTab>
      </TabList>
      {info && (
        <Feedback className="info-note" role="status">
          {info}
        </Feedback>
      )}
      <PollingLaunchStatus task={task} />
      {waitingInCodex && task.thread_id && <Feedback className="info-note" role="status">
        <Link href={codexURL(task.thread_id)}>Open in Codex</Link>
      </Feedback>}
      <div className="detail-tab-stage">
        <div className="panel-body">
          {feedback}
          <div hidden={tab !== "overview"}>
            <div className="overview">
              <ManualLaunchStatus task={task} />
              {pendingLaunches.length > 0 && <LaunchRequests requests={pendingLaunches}
                onApprove={onApprove} disabled={busy || !!drag} />}
              {form}
              <div className="pr-connection">
                <PRControl key={task.id} task={task} busy={busy || !!drag}
                  onSave={task.card_type === "pr" && /^(arcanum_changes|arcanum_review):/.test(task.source_key)
                    ? undefined : onSavePR} />
                <PRStatusBadge task={compactTask(task)} />
              </div>
              {task.card_type === "pr" && task.thread_id && <FixChatName key={`fix-name:${task.id}`} task={task} />}
              <TaskReferences task={task} onOpen={onOpenReference} />
            </div>
          </div>
          {tab === "polling" ? (
            <WorkflowForm key={`workflow-${task.id}`} task={task} busy={busy} configure={activationRequested}
              onSave={onSavePolling} onActivate={onActivate} onLink={onLink} />
          ) : tab === "history" ? (
            <History task={task} />
          ) : null}
        </div>
      </div>
    </>}
  </OverviewForm>;
}

function ExternalLink({ url, label }: { url: string; label: string }) {
  const safe = safeExternalURL(url);
  return safe ? (
    <Link className="detail-link" href={safe} target="_blank" rel="noreferrer">
      {label}
      <span>↗</span>
    </Link>
  ) : (
    <span className="note">
      {label}: {url}
    </span>
  );
}
function CodexConnection({ task, linking, disabled, onToggle }: { task: Pick<Task, "thread_id" | "execution">; linking: boolean; disabled?: boolean; onToggle: () => void }) {
  const running = !!task.thread_id && executionLabel(task) === "Running";
  const icon = <>
    <ServiceIcon service="codex" className="codex-logo" />
    {running && <svg className="codex-running-ring" viewBox="0 0 32 32" role="status" aria-label="Codex running" focusable="false">
      <circle cx="16" cy="16" r="15" />
      <circle className="codex-running-arc" cx="16" cy="16" r="15" pathLength="100" strokeDasharray="25 75" strokeLinecap="round" />
    </svg>}
    {!task.thread_id && <span className="codex-add" aria-hidden="true">＋</span>}
  </>;
  return <span className="codex-connection">{task.thread_id
    ? <><Link className="card-codex-link card-footer-link" aria-label="Open in Codex ↗" title={running ? "Open in Codex · Running" : "Open in Codex"} href={codexURL(task.thread_id)} draggable={false}>{icon}</Link>
      <Button view="flat" className="codex-edit card-footer-link" type="button" aria-haspopup="dialog" aria-label="Edit Codex chat" title="Edit Codex chat" disabled={disabled} onClick={onToggle}><EditIcon /></Button></>
    : <Button view="flat" className="card-codex-link card-footer-link codex-unlinked" type="button" aria-haspopup="dialog" aria-label="Link Codex: no chat linked" title="Link Codex" aria-expanded={linking} disabled={disabled}
      onClick={onToggle}>{icon}</Button>}</span>;
}
function TaskReferences({ task, onOpen }: { task: Task; onOpen?: (id: string) => void }) {
  const genericSource = task.source_url && !arcanumReviewLink(task.source_url);
  const sourceID = task.source_task_id;
  if (!genericSource && !sourceID && !task.ticket_url) return null;
  return <ul className="overview-provenance" aria-label="Task references">
    {task.ticket_url && <li><ExternalLink url={task.ticket_url} label={ticketLabel(task.ticket_url)} /></li>}
    {genericSource && <li><ExternalLink url={task.source_url} label="Open source" /></li>}
    {sourceID && <li><Link className="detail-link" href={`?task=${encodeURIComponent(sourceID)}`}
      onClick={event => {
        if (!onOpen || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onOpen(sourceID);
      }}>Created by source</Link></li>}
  </ul>;
}
function PriorityField({ value, onChange, form }: { value: Priority; onChange: (priority: Priority) => void; form?: string }) {
  const select = <BoardSelect label="Priority" value={value} options={priorityOptions} onChange={onChange} align="end" />;
  return form ? <div className="header-priority" data-overview-form={form}>{select}</div> : <Field label="Priority">{select}</Field>;
}
function LaunchRequests({ requests, onApprove, disabled }: {
  requests: Task["requests"];
  onApprove?: (id: string) => Promise<void>;
  disabled?: boolean;
}) {
  return (
    <section className="summary-block">
      <h3>
        Launch requests <span>{requests.length}</span>
      </h3>
      {requests.map(request => <LaunchRequest key={request.id} request={request}
        onApprove={request.can_approve && onApprove ? () => onApprove(request.id) : undefined} disabled={disabled} />)}
    </section>
  );
}
function LaunchRequest({ request, onApprove, disabled }: {
  request: Task["requests"][number];
  onApprove?: () => Promise<void>;
  disabled?: boolean;
}) {
  const [error, setError] = useState("");
  const label = request.can_approve ? "Awaiting approval" : request.status === "pending_approval" ? "Pending" :
    request.status === "starting" ? "Starting Codex…" : request.status.replaceAll("_", " ");
  const problem = error || request.error_summary;
  return <div className="request">
    <div><strong>{label}</strong><small>{formatTime(request.created_at)}</small></div>
    {request.target_thread_id && <Link className="detail-link" href={codexURL(request.target_thread_id)}>Open target chat ↗</Link>}
    {problem && <Feedback role="alert" className="error-note">{problem}</Feedback>}
    <Disclosure summary="Frozen prompt"><pre>{request.prompt}</pre></Disclosure>
    {onApprove && <div className="request-actions">
      <LaunchApproval onApprove={onApprove} onError={setError} disabled={disabled} />
    </div>}
  </div>;
}
function OverviewForm({ task, busy, onSave, drafts, onFailure, children }: {
  task: Task; busy: boolean; onSave: (input: unknown) => Promise<Task>;
  drafts: Map<string, OverviewDraft>; onFailure: (message: string) => void;
  children: (editor: { title: ReactNode; priority: ReactNode; form: ReactNode; feedback: ReactNode; titleText: string }) => ReactNode;
}) {
  const formID = useId();
  const [draft] = useState(() => {
    const existing = drafts.get(task.id);
    if (existing) return existing;
    const created = new OverviewDraft(task, onSave, onFailure);
    drafts.set(task.id, created);
    return created;
  });
  const [, redraw] = useState(0);
  draft.busy = busy;
  useEffect(() => {
    draft.notify = () => redraw(value => value + 1);
    draft.receive(task);
    return () => { draft.notify = () => {}; };
  }, [draft]);
  useEffect(() => { draft.receive(task); }, [draft, task]);
  const { title, description, priority } = draft.values;
  const change = (values: Partial<OverviewValues>) => {
    draft.values = { ...draft.values, ...values };
    redraw(value => value + 1);
  };
  const composition = {
    onCompositionStart: () => { draft.composing = true; },
    onCompositionEnd: () => { draft.composing = false; void draft.flush(); },
  };
  const titleEditor = <span className="overview-title">
    <BoardTextArea aria-label="Title" form={formID} required view="clear" minRows={1} value={title}
      onChange={e => change({ title: e.target.value.replace(/[\r\n]/g, "") })}
      onBlur={() => draft.enqueue()}
      onInvalid={() => draft.reject("Enter a title before saving Overview.")}
      {...composition}
      onKeyDown={e => {
        if (e.key !== "Enter" || e.metaKey || e.ctrlKey || e.repeat || e.nativeEvent.isComposing) return;
        e.preventDefault();
        e.currentTarget.form?.requestSubmit();
      }} />
  </span>;
  const form = <form id={formID} className="overview-form" aria-busy={!!draft.pending}
    onSubmit={e => { e.preventDefault(); draft.enqueue(true); }}
    onBlur={e => { if (e.target.matches("input, textarea, select")) draft.enqueue(); }}
    onInvalid={() => draft.reject("Enter a title before saving Overview.")}
    {...composition}>
    <DescriptionField value={description} onChange={description => change({ description })} />
  </form>;
  const feedback = (draft.stale || draft.error || draft.message || draft.failed) && <div className="overview-save">
    {draft.stale && <Feedback role="status" theme="warning" className="readiness-notice"
      actions={<Button type="button" disabled={busy || !!draft.pending} onClick={() => draft.reload()}>Reload latest overview</Button>}>
      This task changed. Reload latest settings before saving. Your draft has been preserved.
    </Feedback>}
    {draft.error ? <Feedback className="error-note" actions={draft.failed && !draft.stale &&
      <Button type="button" disabled={busy || !!draft.pending} onClick={() => draft.enqueue(true)}>Retry overview save</Button>}>{draft.error}</Feedback>
      : draft.message && <Feedback role="status" className="overview-status">{draft.message}</Feedback>}
  </div>;
  const priorityEditor = <PriorityField form={formID} value={priority} onChange={priority => {
    change({ priority });
    draft.enqueue();
  }} />;
  return children({ title: titleEditor, priority: priorityEditor, form, feedback, titleText: title });
}
function History({ task }: { task: Task }) {
  const titleID = useId();
  const [events, setEvents] = useState<TaskEvent[]>();
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let current = true;
    api<TaskEvent[]>(`/v1/tasks/${encodeURIComponent(task.id)}/events`)
      .then((e) => {
        if (current) {
          setEvents(e.slice().reverse());
          setError("");
        }
      })
      .catch((e) => {
        if (current) setError(e.message);
      });
    return () => {
      current = false;
    };
  }, [task.id, task.version, task.updated_at, retry]);
  return (
    <>
      {error && (
        <Feedback role="alert" className="error-note" actions={<Button type="button" onClick={() => { setError(""); setRetry(n => n + 1); }}>Retry history</Button>}>
          {error}
        </Feedback>
      )}
      <h3 id={titleID}>Task history</h3>
      {!events && !error && <p role="status" className="note">Loading history…</p>}
      {events?.length ? <ol className="history-timeline" role="list" aria-labelledby={titleID}>
        {events.map(event => <TaskHistoryEvent key={event.id} event={event} />)}
      </ol> : events && <p className="note">No events yet.</p>}
      <LaunchRequests requests={task.requests} />
    </>
  );
}
export function NewTask({
  busy,
  linkedPR,
  onSave,
}: {
  busy: boolean;
  linkedPR?: string;
  onSave: (input: unknown) => Promise<void>;
}) {
  const [cardType, setCardType] = useState<"task" | "pr">("task");
  const [sourceURL, setSourceURL] = useState("");
  const [ticket, setTicket] = useState("");
  const [chat, setChat] = useState({ raw: "", title: "" });
  const threadID = parseThreadID(chat.raw);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [priority, setPriority] = useState<Priority>("normal");
  const [error, setError] = useState("");
  const [lookupError, setLookupError] = useState("");
  const [lookupState, setLookupState] = useState<"idle" | "loading" | "applied">("idle");
  const titleEdited = useRef(false);
  const lookupGeneration = useRef(0);
  const lastLookup = useRef("");
  const submitting = useRef(false);
  useEffect(() => () => { lookupGeneration.current++; }, []);

  const resetLookup = () => {
    lookupGeneration.current++;
    lastLookup.current = "";
    setLookupState("idle");
    setLookupError("");
  };
  const changeTicket = (value: string) => {
    resetLookup();
    setTicket(value);
    if (!titleEdited.current) setTitle("");
  };
  const lookupTicket = async (value: string, explicit = false) => {
    const key = trackerTicketKey(value);
    if (!key || lastLookup.current === key || (titleEdited.current && !explicit)) return;
    lastLookup.current = key;
    const generation = ++lookupGeneration.current;
    setLookupState("loading");
    setLookupError("");
    try {
      const issue = await api<{ summary: string }>("/v1/tracker/lookup", "POST", { ticket: key });
      if (generation !== lookupGeneration.current) return;
      titleEdited.current = false;
      setTitle(issue.summary);
      setLookupState("applied");
    } catch (err) {
      if (generation !== lookupGeneration.current) return;
      lastLookup.current = "";
      setLookupState("idle");
      setLookupError((err as Error).message);
    }
  };
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting.current) return;
    if (chat.raw && !threadID) {
      setError("Enter a chat ID or a codex://threads/ link.");
      return;
    }
    submitting.current = true;
    try {
      await onSave({
        title: title.trim() || chat.title,
        ...(threadID && { thread_id: threadID }),
        description,
        priority,
        card_type: cardType,
        ...(linkedPR && { linked_pr_id: linkedPR }),
        ticket_url: cardType === "task" ? ticket : "",
        source_url: cardType === "pr" ? sourceURL : "",
        column: "todo",
        config: emptyConfig(),
      });
    } catch (err) {
      setError((err as Error).message);
    } finally {
      submitting.current = false;
    }
  };
  return (
    <div className="panel-body">
      <form className="new-task-form" onSubmit={(e) => void submit(e)}>
        <Field label="Title">
          <BoardInput required={!chat.raw} placeholder={threadID ? chat.title || "Use chat title" : undefined} value={title} onChange={(e) => {
            resetLookup();
            titleEdited.current = !!e.target.value;
            setTitle(e.target.value);
          }} />
        </Field>
        <Field label="Description">
          <BoardTextArea rows={3} value={description} onChange={e => setDescription(e.target.value)} />
        </Field>
        <div className="field-pair">
          {linkedPR ? <Field label="Linked PR"><Link href={`https://a.yandex-team.ru/review/${linkedPR}`} target="_blank" rel="noreferrer">#{linkedPR}</Link></Field> :
          <Field label="Card type">
            <BoardSelect label="Card type" value={cardType} disabled={busy}
              options={[{ value: "task", label: "Task" }, { value: "pr", label: "PR" }]}
              onChange={value => { resetLookup(); setCardType(value); }} />
          </Field>}
          <PriorityField value={priority} onChange={setPriority} />
        </div>
        {cardType === "pr" ? (
          <Field label="Arcanum PR">
            <BoardInput required value={sourceURL} onChange={e => setSourceURL(e.target.value)} placeholder="PR number or URL" />
          </Field>
        ) : (
          <div className="new-task-ticket">
            <Field label="Tracker ticket">
              <BoardInput value={ticket} placeholder="Ticket key or Tracker URL"
                onChange={e => changeTicket(e.target.value)}
                onBlur={() => void lookupTicket(ticket)}
                onPaste={e => {
                  const value = e.clipboardData.getData("text");
                  e.preventDefault();
                  changeTicket(value);
                  void lookupTicket(value);
                }}
                onKeyDown={e => {
                  if (e.key === "Enter" && !e.metaKey && !e.ctrlKey && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    void lookupTicket(ticket);
                  }
                }} />
            </Field>
            <Button type="button" loading={lookupState === "loading"}
              disabled={busy || !trackerTicketKey(ticket) || lookupState === "applied"}
              onClick={() => void lookupTicket(ticket, true)}>
              {lookupState === "applied" ? "Title loaded" : "Use ticket title"}
            </Button>
            {lookupError && <Feedback className="lookup-error">{lookupError}</Feedback>}
          </div>
        )}
        <NewTaskChatField busy={busy} onChange={(raw, chatTitle) => {
          setChat({ raw, title: chatTitle });
          setError("");
        }} />
        {error && <Feedback>{error}</Feedback>}
        <Button type="submit" view="action" disabled={busy || lookupState === "loading"}>
          Create task
        </Button>
      </form>
    </div>
  );
}
export function NewSource({
  busy,
  onSave,
}: {
  busy: boolean;
  onSave: (input: Pick<Task, "title" | "column" | "config" | "polling">) => Promise<Task>;
}) {
  return (
    <div className="panel-body">
      <h2>Connect a source</h2>
      <SourceEditor
        busy={busy}
        onSave={async (polling, enabled, _version, title) => {
          return onSave({
            title,
            column: enabled ? "polling" : "todo",
            config: emptyConfig(),
            polling,
          });
        }}
      />
    </div>
  );
}
