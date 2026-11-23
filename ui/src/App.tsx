import { FixChatName } from "./CreateChat";
import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode, Ref } from "react";
import { api, APIError } from "./api";
import { compareBoardTasks, placeTask } from "./taskOrder";
import { doneDay, doneDayLabel } from "./doneChronology";
import { BoardMotion } from "./boardMotion";
import { BoardLanes } from "./BoardLanes";
import { BoardSection } from "./BoardSection";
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
import { Field, PromptFields, TaskChatForm } from "./forms";
import { EditIcon, ScheduleIcon, ServiceIcon, SourceIcon } from "./ServiceIcons";

type Panel = "details" | "new-task" | "new-source" | "add-chat";
import { SourceEditor } from "./SourceEditor";
import { WorkflowForm } from "./Workflow";
import { TicketControl } from "./TicketControl";
import { PRControl } from "./PRControl";
import { DetailPlaceholder } from "./DetailPlaceholder";
import { useDetailPresence } from "./useDetailPresence";
import { useTabSlide } from "./useTabSlide";
import { DescriptionField } from "./DescriptionField";
import { ChipSelect } from "./ChipSelect";
import { CardPollers } from "./CardPollers";
import { PRStatusBadge } from "./PRStatusBadge";
import { PRDoneDialog } from "./PRDoneDialog";
import {
  acceptPersonalBoard, cardMatchesQuery, loadingPersonalBoard, personalBoardLayout,
  personalListNotice, PRLaneHeader, type BoardSectionID, type InlineEditLocation,
} from "./PersonalPRBoard";
import type { PersonalBoard } from "./PersonalPRBoard";
import { browserViewStorage, personalPRSnapshotPath, usePRBoardPreferences } from "./usePRBoardPreferences";
import type { BoardViewStorage } from "./usePRBoardPreferences";
const columnIcons: Record<Column, string> = { inbox: "↓", todo: "●", polling: "◷", done: "✓" };
const columnOptions = columns.map(value => ({ value, label: labels[value], icon: columnIcons[value] }));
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

export function CardPriority({ task, disabled, onChange }: {
  task: Pick<Card, "priority" | "title">;
  disabled?: boolean;
  onChange: (priority: Priority) => void;
}) {
  return <select className={`card-priority ${task.priority || "normal"}`} aria-label={`Priority for ${task.title}`}
    title={`${task.priority || "normal"} priority`} value={task.priority || "normal"} disabled={disabled}
    onChange={event => onChange(event.target.value as Priority)}>
    <option value="low">↓ Low</option><option value="normal">— Normal</option><option value="high">↑ High</option>
  </select>;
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
  boardLane,
  boardSection,
  boardRoles,
  onInlineEditing,
}: {
  task: Card;
  sourceKind?: SourceKind;
  selected: boolean;
  onSelect: () => void;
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
  boardLane?: string;
  boardSection?: BoardSectionID;
  boardRoles?: string;
  onInlineEditing?: (id: string, location: InlineEditLocation) => () => void;
}) {
  const [linking, setLinking] = useState(false);
  const [editingTicket, setEditingTicket] = useState(false);
  const [controlError, setControlError] = useState("");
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
  return (
    <div className={`card-with-link${selected ? " selected" : ""}${grabbed ? " grabbed" : ""}${saving ? " saving" : ""}`}>
    <button
      className={`task-card ${selected ? "selected" : ""}${grabbed ? " grabbed" : ""}${saving ? " saving" : ""}`}
      data-task-id={task.id}
      aria-busy={saving}
      onClick={onSelect}
      onPointerDown={onPointerDown}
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
      <CardHeading task={task} sourceKind={sourceKind} />
      {task.description && (
        <span className="card-description">{task.description}</span>
      )}
      <CardPollers polling={task.polling} column={task.column} />
      {task.requests?.some((r) =>
        ["pending_approval", "starting"].includes(r.status),
      ) && <span className="request-hint">Launch request · Telegram</span>}
    </button>
      <CardPriority task={task} disabled={controlsDisabled || !onPriority}
        onChange={priority => {
          setControlError("");
          void onPriority?.(priority).catch(err => setControlError(err.message));
        }} />
    <CardFooter task={task} disabled={controlsDisabled} linking={linking} onTicket={onTicket}
      onTicketEdit={setEditingTicket} onToggleChat={onLink ? () => setLinking(!linking) : undefined} />
    {linking && onLink && <div className="card-chat-form">
      <TaskChatForm task={task} busy={controlsDisabled} onLink={onLink} inline submitLabel={task.thread_id ? "Save chat" : "Link chat"} onSaved={() => setLinking(false)} onCancel={() => setLinking(false)} />
    </div>}
    {controlError && <p role="alert" className="error-note">{controlError}</p>}
    </div>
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
  const tabStage = useRef<HTMLDivElement>(null);
  const [detailActivation, setDetailActivation] = useState(0);
  // Keep the last editor mounted while dismissed so explicit-save drafts survive.
  const [detailDismissed, setDetailDismissed] = useState(false);
  const overviewDrafts = useRef(new Map<string, OverviewDraft>());
  const [overviewFailureID, setOverviewFailureID] = useState("");
  const [activeTasks,setActiveTasks]=useState<Card[]>([]);
  const [doneTasks,setDoneTasks]=useState<Card[]>([]);
  const tasks=[...activeTasks,...doneTasks];
  const tasksRef=useRef(tasks);tasksRef.current=tasks;
  const acceptedCards=useRef(new Map<string,Card>());
  const [detail, setDetail] = useState<Task>();
  const setTasks=(value:Card[]|((current:Card[])=>Card[]))=>{
    const next=typeof value==="function"?value(tasksRef.current):value;
    tasksRef.current=next;
    setActiveTasks(next.filter(card=>card.column!=="done"));
    setDoneTasks(next.filter(card=>card.column==="done"));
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
  const { collapsedSections, collapsed: collapsedPRs, toggleSection, toggleLane } = usePRBoardPreferences(personalPRs, getViewStorage);
  const lastLinkedIDs = useRef<string[]>([]);
  const [showDone, setShowDone] = useState(() => {
    try {
      return getViewStorage().getItem("codex-tg.show-done") === "true";
    } catch {
      return false;
    }
  });
  const [activationRequested, setActivationRequested] = useState(false);
  const [connection, setConnection] = useState("Connecting"),
    [loaded, setLoaded] = useState(false),
    [busy, setBusy] = useState(false);
  const [drag, setDrag] = useState<{ id: string; height: number } | null>(null);
  const [insertion, setInsertion] = useState<DropPosition | null>(null);
  const [savingID, setSavingID] = useState("");
  const dragRef = useRef<string | null>(null),
    pendingMove = useRef(false),
    queuedRefresh = useRef(false),
    refreshError = useRef(false),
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
    void api<PersonalBoard>(personalPRSnapshotPath(getViewStorage)).then(snapshot => {
      if (mounted.current && id === refreshID.current && snapshot?.outgoing && snapshot?.assigned) {
        setPersonalPRs(previous => acceptPersonalBoard(previous, snapshot));
      }
    }).catch(() => {
      if (!mounted.current || id !== refreshID.current) return;
      setPersonalPRs(previous => acceptPersonalBoard(previous, {
        ...previous,
        outgoing: { items: [], status: "error" },
        assigned: { items: [], status: "error" },
      }));
    });
    try {
      const next = await api<Card[]>("/v1/task-cards");
      if (mounted.current && id === refreshID.current) {
        if (dragRef.current || pendingMove.current) {
          queuedRefresh.current = true;
          return;
        }
        // Active refreshes never fetch or replace the archive cache.
        const fresh=next.filter(card=>card.column!=="done").map(card=>{
          const owned=acceptedCards.current.get(card.id);
          if(owned&&owned.version>card.version)return owned;
          if(owned&&card.version>=owned.version)acceptedCards.current.delete(card.id);
          return card;
        });
        setActiveTasks(fresh.filter(card=>card.column!=="done"));
        const activeIDs=new Set(fresh.filter(card=>card.column!=="done").map(card=>card.id));
        setDoneTasks(current=>current.filter(card=>!activeIDs.has(card.id)));
        setLoaded(true);
        if (refreshError.current) setError("");
        refreshError.current = false;
      }
    } catch (e) {
      if (mounted.current && id === refreshID.current) {
        refreshError.current = true;
        setError((e as Error).message);
        setConnection("Disconnected");
      }
    }
  }, [getViewStorage]);
  useEffect(() => {
    mounted.current = true;
    void refresh();
    const stream = new EventSource("/v1/task-events");
    stream.addEventListener("invalidate", () => {
      setConnection("Live");
      void refresh();
      setDetailRevision((n) => n + 1);
    });
    stream.onopen = () => {
      setConnection("Live");
      void refresh();
      setDetailRevision((n) => n + 1);
    };
    stream.onerror = () => { setConnection("Reconnecting"); };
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
  const archiveRequest=useRef(0);
  useEffect(()=>{
    const request=++archiveRequest.current;
    if(!showDone)return;
    api<Card[]>("/v1/task-cards?column=done").then(cards=>{
      if(!mounted.current||request!==archiveRequest.current)return;
      const currentActive=new Map(tasksRef.current.filter(card=>card.column!=="done").map(card=>[card.id,card]));
      const merged=new Map<string,Card>();
      for(const card of cards){
        const owned=acceptedCards.current.get(card.id);
        const latest=owned&&owned.version>=card.version?owned:card;
        if(latest.column==="done"&&(!currentActive.has(latest.id)||currentActive.get(latest.id)!.version<latest.version))merged.set(latest.id,latest);
      }
      for(const card of acceptedCards.current.values())if(card.column==="done"&&(!currentActive.has(card.id)||currentActive.get(card.id)!.version<card.version)&&(!merged.has(card.id)||merged.get(card.id)!.version<card.version))merged.set(card.id,card);
      setActiveTasks(current=>current.filter(card=>!merged.has(card.id)||merged.get(card.id)!.version<card.version));
      setDoneTasks([...merged.values()]);
    }).catch(e=>{if(request===archiveRequest.current)setError(e.message)});
    return()=>{++archiveRequest.current};
  },[showDone]);
  const selectedCard = tasks.find((t) => t.id === selectedID) || (detail?.id===selectedID?compactTask(detail):undefined);
  const detailVisible = panel !== "details" || (!detailDismissed && !!selectedID);
  const detailPresent = useDetailPresence(detailContent, detailVisible, `${panel}:${selectedID}:${detailActivation}`);
  const captureTab = useTabSlide(tabStage, ["overview", "polling", "history"].indexOf(tab), selectedID, detailVisible && panel === "details");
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
  const dismissDetails = useCallback(() => {
    if (panel !== "details" || detailDismissed || !selectedID) return;
    const focused = document.activeElement;
    if (focused instanceof HTMLElement && detailPanel.current?.contains(focused)) focused.blur();
    setDetailDismissed(true);
    setInfo("");
    setActivationRequested(false);
    const url = new URL(window.location.href);
    url.searchParams.delete("task");
    window.history.replaceState(null, "", url);
  }, [panel, detailDismissed, selectedID]);
  useEffect(() => {
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing || e.repeat || e.defaultPrevented) return;
      if (dragRef.current) {
        cancelledDrag.current = true;
        if (!motion.current!.cancel()) clearDrag();
        return;
      }
      // Escape belongs to the native selector popup while it owns focus.
      if (e.target instanceof HTMLSelectElement) return;
      dismissDetails();
    };
    const outsidePointerDown = (e: PointerEvent) => {
      if (e.button !== 0 || dragRef.current || !(e.target instanceof Node)) return;
      // Selecting another card/source replaces the view directly, without an
      // empty-panel flash between pointerdown and click (or during a drag).
      if (e.target instanceof Element && e.target.closest(".task-card, .source-item, .linked-pr-row, .board-section-heading")) return;
      if (!detailPanel.current?.contains(e.target)) dismissDetails();
    };
    window.addEventListener("keydown", escape);
    // Native select popups can retarget click to the page. Dismiss only for
    // an actual pointer press outside, before the destination click runs.
    window.addEventListener("pointerdown", outsidePointerDown, true);
    return () => {
      window.removeEventListener("keydown", escape);
      window.removeEventListener("pointerdown", outsidePointerDown, true);
    };
  }, [dismissDetails, refresh]);
  const select = (task: Card) => {
    setDetailActivation(value => value + 1);
    detailVersion.current = 0;
    setSelectedID(task.id);
    setPanel("details");
    if (!detailDismissed || task.id !== selectedID) setTab("overview");
    setDetailDismissed(false);
    setInfo("");
    setActivationRequested(false);
    const url = new URL(window.location.href);
    url.searchParams.set("task", task.id);
    window.history.replaceState(null, "", url);
  };
  const open = (next: Panel) => {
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
  const move = async (task: Card, column: Column, beforeID = "") => {
    if (pendingMove.current || busy || (column === "done" && task.column === "done")) return;
    if (column === "done") beforeID = "";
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
    refreshError.current = false;
    setTasks(placeTask(tasks, task, column, beforeID));
    try {
      const draft = overviewDrafts.current.get(task.id);
      await draft?.settle();
      const expectedVersion = (draft?.rebase({ expected_version: task.version }).expected_version as number | undefined) ?? task.version;
      const sameColumn = task.column === column;
      const response = await api<Task | Card>(`/v1/tasks/${task.id}/${sameColumn ? "reorder" : "move"}`, "POST", {
        expected_version: expectedVersion,
        column,
        before_task_id: beforeID,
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
      setTasks((current) =>
        current.map((t) => {
          if (t.id !== saved.id) return t;
          // Server insertion may include cards created during this gesture.
          // Keep all visible ordering coordinates together until a complete
          // snapshot replaces them; merge the returned version/settings now.
          return saved.column === t.column
            ? { ...saved, position: t.position }
            : saved;
        }),
      );
      setInfo("");
    } catch (e) {
      if (!mounted.current) return;
      setTasks(previous);
      setError(e instanceof APIError && e.status === 409
        ? "This card or its position changed. The board is refreshing; retry your move."
        : `Position was not saved: ${(e as Error).message}`);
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
  const insertionAt = (element: HTMLElement, y: number, column: Column): DropPosition | null => {
    const moving = tasks.find(task => task.id === dragRef.current);
    const lane = element.dataset.lane;
    if (column === "done") return { column, beforeID: "", lane };
    if (moving && activeLaneFor(moving) !== lane) return null;
    const candidates = Array.from(element.querySelectorAll<HTMLElement>("[data-task-id]"))
      .filter((card) => card.dataset.taskId !== dragRef.current);
    const before = candidates.find((card) => {
      const rect = motion.current!.layoutRect(card.closest<HTMLElement>(".card-with-link") || card);
      return y < rect.top + rect.height / 2;
    });
    return { column, beforeID: before?.dataset.taskId || "", lane };
  };
  const finishDrag = (target: DropPosition | null) => {
    const task = tasks.find(t => t.id === dragRef.current);
    clearDrag(false);
    const original = (task?.column === "done" ? doneTasks : cardsInLane(task?.id)).filter(t => t.column === task?.column).sort(compareBoardTasks);
    const next = original[original.findIndex(t => t.id === task?.id) + 1]?.id || "";
    if (task && target && !(task.column === target.column && (target.column === "done" || next === target.beforeID))) {
      void move(task, target.column, target.beforeID);
    } else if (queuedRefresh.current) void refresh();
  };
  const drop = (e: React.DragEvent<HTMLElement>, column: Column) => {
    e.preventDefault();
    if (cancelledDrag.current || pendingMove.current || !dragRef.current) return;
    const lane = e.currentTarget.dataset.lane;
    const target = !showDone && column === "done" ? { column, beforeID: "" }
      : insertion?.column === column && insertion.lane === lane
        ? insertion : insertionAt(e.currentTarget, e.clientY, column);
    finishDrag(target);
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
        : "Task created. Launch requests are started in Telegram.",
    );
  };
  const searchText = query.trim().toLowerCase();
  const searchPR = arcanumReviewLink(query.trim());
  const searchNeedle = searchPR?.id || (/^#[1-9]\d*$/.test(searchText) ? searchText.slice(1) : searchText);
  const sources = tasks.filter(isSource);
  const layout = personalBoardLayout(personalPRs, collapsedSections, activeTasks.filter(t => !isSource(t)), searchNeedle, inlineEdits);
  useLayoutEffect(() => {
    if (layout.groups.linked.length) lastLinkedIDs.current = layout.groups.linked.map(({ pr }) => pr.id);
  }, [layout.groups.linked]);
  const activeLaneFor = (card: Card) => card.column === "done"
    ? layout.lanes.find(group => group.pr.id === effectivePRID(card))?.pr.id
    : layout.laneByCard.get(card.id);
  const cardsInLane = (cardID?: string) => {
    const lane = cardID && layout.laneByCard.get(cardID);
    return lane ? layout.lanes.find(group => group.pr.id === lane)!.cards : layout.loose;
  };
  const beginDrag = (id: string, height: number) => {
    const laneCards = doneTasks.some(card => card.id === id) ? doneTasks : cardsInLane(id);
    const task = laneCards.find(t => t.id === id);
    if (!task || busy) return false;
    cancelledDrag.current = false;
    dragRef.current = id;
    queuedRefresh.current = true;
    ++refreshID.current;
    const list = laneCards.filter(t => t.column === task.column).sort(compareBoardTasks);
    const beforeID = list[list.findIndex(t => t.id === id) + 1]?.id || "";
    setDrag({ id, height });
    setInsertion({ column: task.column, beforeID, lane: layout.laneByCard.get(id) });
    return true;
  };
  motion.current.callbacks = {
    start: beginDrag,
    over: insertionAt,
    target: target => setInsertion(old => old?.column === target?.column && old?.beforeID === target?.beforeID && old?.lane === target?.lane ? old : target),
    drop: finishDrag,
  };
  const selectedSourceKind = selected ? taskSourceKind(selected, sources.find(source => source.id === selected.source_task_id)) : undefined;
  const renderColumns = (cards: Card[], lane?: string, archive = false, section?: BoardSectionID, roles?: string) => (
    <div className={`board-columns${lane ? " pr-lane-columns" : ""}${archive ? " done-archive" : " done-hidden"}`}>
      {columns.filter(column => archive ? column === "done" : column !== "done").map((column) => {
        const list = cards
          .filter((t) => t.column === column)
          .sort(compareBoardTasks);
        const placeholder = column !== "done" && drag && insertion?.column === column && insertion.lane === lane ? (
          <div
            className="drop-placeholder"
            role="status"
            aria-label="Drop task here"
            style={{ minHeight: drag.height || 100 }}
          />
        ) : null;
        return (
          <section
            key={column}
            className={`column ${column}${column === "done" && drag && insertion?.column === "done" && insertion.lane === lane && activeTasks.some(t => t.id === drag.id) ? " done-drop-active" : ""}`}
            data-column={column}
            data-lane={lane}
            aria-label={`${labels[column]} column`}
            onDragOver={(e) => {
              if (!dragRef.current || pendingMove.current) return;
              const target = insertionAt(e.currentTarget, e.clientY, column);
              if (!target) return;
              e.preventDefault();
              e.dataTransfer.dropEffect = "move";
              setInsertion(target);
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setInsertion(null);
            }}
            onDrop={(e) => drop(e, column)}
          >
            <div className="column-heading">
              <h2>
                <span className="column-dot" />
                {labels[column]}{" "}
                <span className="count">{list.length}</span>
              </h2>
              {column === "todo" && !lane && (
                <button className="column-add" type="button" aria-label="Add a task" title="Add a task" onClick={() => open("new-task")}>
                  <svg width="16" height="16" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" aria-hidden="true"><path d="M10 4v12M4 10h12" /></svg>
                </button>
              )}
            </div>
            <div className="column-cards">
              {list.map((task, index) => (
                <Fragment key={task.id}>
                  {column === "done" && (index === 0 || doneDay(task.done_at) !== doneDay(list[index - 1].done_at)) && (
                    <h3 className="done-day">{doneDayLabel(doneDay(task.done_at))}</h3>
                  )}
                  <div className={`card-slot${drag?.id === task.id ? " drag-origin" : ""}`}>
                    {insertion?.beforeID === task.id && placeholder}
                    <TaskCard
                      task={task}
                      boardLane={lane}
                      boardSection={section}
                      boardRoles={roles}
                      onInlineEditing={onInlineEditing}
                      sourceKind={taskSourceKind(task, sources.find(s => s.id === task.source_task_id))}
                      selected={visibleSelection === task.id}
                      grabbed={drag?.id === task.id}
                      saving={savingID === task.id}
                      disabled={busy}
                      onSelect={() => select(task)}
                      controlsDisabled={busy || !!drag}
                      onPriority={(priority) => saveCardPriority(task, priority)}
                      onTicket={(url, version) => saveTicket(task, url, version)}
                      onLink={(thread_id, expected_version) => mutate<Task>(`/v1/tasks/${task.id}/chat`, "POST", { expected_version, thread_id })}
                      onPointerDown={e => motion.current!.pointerDown(e.nativeEvent, task.id, e.currentTarget, busy)}
                      onDragStart={e => {
                        if (busy) { e.preventDefault(); return; }
                        beginDrag(task.id, (e.currentTarget.closest(".card-with-link") || e.currentTarget).getBoundingClientRect().height);
                      }}
                      onDragEnd={() => clearDrag()}
                    />
                  </div>
                </Fragment>
              ))}
              {insertion?.beforeID === "" && placeholder}
              {!list.length && !placeholder && !lane && (
                <div className="empty-column" role="img" aria-label={loaded ? `${labels[column]} is empty` : `Loading ${labels[column]}`} aria-busy={!loaded} />
              )}
            </div>
          </section>
        );
      })}
    </div>
  );
  const renderPRLanes = (section: "outgoing" | "assigned" | "linked") => layout.groups[section].map(({ pr, roles, cards }) => {
    const canMove = pr.lifecycle === "merged" && activeTasks.some(card => effectivePRID(card) === pr.id && !isSource(card));
    const onMoveDone = canMove ? () => setMovingPR(pr.id) : undefined;
    const folded = collapsedPRs.has(pr.id);
    const content = cards.length > 0 ? <details className="pr-lane" open={!folded}>
      <PRLaneHeader pr={pr} roles={roles} onToggleLane={() => toggleLane(pr.id)} onMoveDone={onMoveDone} busy={busy || !!drag} />
      <div className="pr-lane-body" inert={folded} aria-hidden={folded || undefined}>
        {renderColumns(cards, pr.id, false, section, [...roles].join(","))}
      </div>
    </details> : <div className="pr-lane"><PRLaneHeader pr={pr} roles={roles} collapsedOnly onMoveDone={onMoveDone} busy={busy || !!drag} /></div>;
    return { id: pr.id, content };
  });
  const renderSection = (id: BoardSectionID) => <BoardSection id={id}
    count={layout.counts[id]} notice={personalListNotice(personalPRs, id)}
    collapsed={collapsedSections.has(id)} disabled={!!drag} onToggle={() => {
      if (!dragRef.current) toggleSection(id);
    }}>
    {id === "unlinked" ? <div className="pr-lane-body">{renderColumns(layout.loose, undefined, false, id)}</div>
      : <BoardLanes lanes={renderPRLanes(id)} moved={prID => layout.sectionsByPR.has(prID)} />}
  </BoardSection>;
  const linkedMoved = lastLinkedIDs.current.some(id => {
    const section = layout.sectionsByPR.get(id);
    return section && section !== "linked";
  });
  return (
    <div className={`app ${collapsed ? "sources-collapsed" : ""}`}>
      <header className="app-header">
        <div className="brand">
          <span className="brand-mark">c</span>
          <div>
            <strong>Codex</strong>
          </div>
        </div>
        <div className="header-status">
          <span
            className={`connection-dot ${connection === "Live" ? "live" : ""}`}
          />
          {connection}
        </div>
        <button onClick={() => open("add-chat")}>Add chat</button>
        <button className="primary" onClick={() => open("new-task")}>
          ＋ New task
        </button>
        <div className="header-board-tools">
          <span className="done-toggle-slot">
            <span className="done-toggle-size" aria-hidden="true">{showDone ? "Hide Done" : "Show Done"}</span>
            <button
              className={`done-toggle${drag && !showDone ? " done-drop-target" : ""}${insertion?.column === "done" && !showDone ? " drop-active" : ""}`}
              aria-label={drag && !showDone ? "Drop task in Done" : showDone ? "Hide Done" : "Show Done"}
              aria-pressed={showDone}
              onDragOver={e => {
                if (showDone || !dragRef.current || pendingMove.current) return;
                e.preventDefault();
                e.dataTransfer.dropEffect = "move";
                setInsertion({ column: "done", beforeID: "" });
              }}
              onDragLeave={e => {
                if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setInsertion(null);
              }}
              onDrop={e => { if (!showDone && dragRef.current) drop(e, "done"); }}
              onClick={() => {
                if (dragRef.current) return;
                const visible = !showDone;
                setShowDone(visible);
                try {
                  getViewStorage().setItem("codex-tg.show-done", String(visible));
                } catch {
                  // The toggle still works when browser storage is unavailable.
                }
              }}
            >
              {drag && !showDone ? <><span className="done-drop-icon" aria-hidden="true">✓</span><span>Done</span><small>Drop here</small></> : showDone ? "Hide Done" : "Show Done"}
            </button>
          </span>
          <label className="search">
            <span aria-hidden="true">⌕</span>
            <input
              aria-label="Search tasks"
              placeholder="Find a task…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              disabled={!!drag}
            />
            <kbd>⌕</kbd>
          </label>
        </div>
      </header>
      <aside className="sources">
        <div className="sources-heading">
          <h2>{collapsed ? "" : "Sources"}</h2>
          <button
            className="icon-button"
            aria-label={collapsed ? "Expand sources" : "Collapse sources"}
            onClick={() => setCollapsed(!collapsed)}
          >
            {collapsed ? "›" : "‹"}
          </button>
        </div>
        <button
          className={`source-add${collapsed ? " icon-button" : ""}`}
          aria-label="Add source"
          onClick={() => open("new-source")}
        >
          {collapsed ? "＋" : "＋ Add source"}
        </button>
        <div className="source-list">
          {sources.map((source) => {
            const status = source.column === "polling" ? "Polling" : `Paused · ${labels[source.column]}`;
            const kind = taskSourceKind(source);
            return <button
              key={source.id}
              className={`source-item ${visibleSelection === source.id ? "selected" : ""}`}
              aria-label={`${source.title} · ${status}`}
              title={`${source.title} · ${status}`}
              onClick={() => select(source)}
            >
              <span className="source-symbol">
                {kind ? <SourceIcon kind={kind} /> : source.polling?.type === "cron" ? <ScheduleIcon /> : "↗"}
              </span>
              {!collapsed && <span><strong>{source.title}</strong><small>{status}</small></span>}
              <i className={`source-dot ${source.column === "polling" ? "active" : ""}`} aria-hidden="true" />
            </button>;
          })}
          {!collapsed && !sources.length && <p className="empty-sources">Connect a PR inbox or a schedule.</p>}
        </div>
      </aside>
      <main className="board" aria-label="Task board" onClickCapture={e => {
        if (motion.current!.suppressClick(e.nativeEvent)) { e.preventDefault(); e.stopPropagation(); }
      }}>
        {error && (
          <div role="alert" className="error-banner">
            <span>{error}</span>
            {overviewFailureID && overviewDrafts.current.get(overviewFailureID)?.failed && overviewFailureID !== visibleSelection && <button onClick={() => {
              const failedTask = tasks.find(task => task.id === overviewFailureID);
              if (failedTask) select(failedTask);
            }}>Open failed task</button>}
            <button onClick={() => void refresh()}>Refresh</button>
          </div>
        )}
        {personalPRs.ticket_match_notice && <div role="status" className="error-banner">{personalPRs.ticket_match_notice}</div>}
        {renderSection("outgoing")}
        {renderSection("assigned")}
        {renderSection("unlinked")}
        <BoardLanes lanes={layout.counts.linked ? [{ id: "linked", content: renderSection("linked") }] : []}
          moved={() => linkedMoved} />
        {showDone && renderColumns(doneTasks.filter(card => !isSource(card) && cardMatchesQuery(card, searchNeedle)), undefined, true)}
      </main>
      {movingPR && <PRDoneDialog key={movingPR} id={movingPR} onClose={() => setMovingPR("")}
        onConflict={() => void refresh()} onMoved={cards => {
          for (const card of cards) acceptCard(card);
          void refresh();
        }} />}
      <aside ref={detailPanel} className={`detail-panel${panel === "details" && (detailDismissed || !selectedCard) ? " detail-panel-empty" : ""}`} aria-label="Task details and settings" onKeyDown={(e) => {
        if (e.key !== "Enter" || !(e.metaKey || e.ctrlKey) || e.repeat || e.nativeEvent.isComposing) return;
        const target = e.target as HTMLElement;
        const form = target.closest("form") || (target instanceof HTMLTextAreaElement || target instanceof HTMLSelectElement || target instanceof HTMLInputElement || target instanceof HTMLButtonElement ? target.form : null);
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
          <span className="eyebrow">
            {panel === "details"
              ? "SOURCE SETTINGS"
              : panel === "new-source"
                ? "NEW SOURCE"
                : panel === "add-chat"
                  ? "LINK A CHAT"
                  : "NEW TASK"}
          </span>
          {panel !== "details" && (
            <button
              className="icon-button"
              aria-label="Close editor"
              onClick={() => open("details")}
            >
              ×
            </button>
          )}
        </div>}
        {panel==="details"&&selected?.column==="done"&&<div className="panel-header">
          <button type="button" disabled={busy} onClick={()=>setManualDetailRevision(n=>n+1)}>Reload details</button>
        </div>}
        {panel === "details" && selected && detailError && (
          <div className="panel-body">
            <p role="alert" className="error-note">{detailError}</p>
            <button onClick={() => setManualDetailRevision((n) => n + 1)}>Retry details</button>
          </div>
        )}
        {panel === "details" && selectedID && !selected ? (
          <div className="panel-body"><h2>{selectedCard?.title || "Task details"}</h2>
            {detailError ? <><p role="alert" className="error-note">{detailError}</p><button onClick={() => setManualDetailRevision((n) => n + 1)}>Retry details</button></> : <p role="status">Loading details…</p>}
          </div>
        ) : panel === "details" && selected && isSource(selected) ? (
          <>
            <div className="detail-heading">
              <h2>{selected.title}</h2>
            </div>
            <div className="panel-body">
              <SourceEditor
                key={selected.id}
                task={selected}
                busy={busy}
                onSave={async (p, _enabled, expectedVersion) => {
                  const saved = await mutate<Task>(
                    `/v1/tasks/${selected.id}/polling`,
                    "PUT",
                    { expected_version: expectedVersion, polling: p },
                  );
                  return saved;
                }}
                onToggle={async (enabled, expectedVersion) => {
                  const moved = await mutate<Task>(
                    `/v1/tasks/${selected.id}/move`,
                    "POST",
                    {
                      expected_version: expectedVersion,
                      column: enabled ? "polling" : "todo",
                      position: selected.position,
                    },
                  );
                  return moved;
                }}
              />
            </div>
          </>
        ) : panel === "details" && selected ? (
          <TaskInspector key={selected.id} task={selected} sourceKind={selectedSourceKind} busy={busy} drag={!!drag}
            drafts={overviewDrafts.current} tab={tab} tabStage={tabStage} info={info} activationRequested={activationRequested}
            onFailure={message => {
              if (message) { setOverviewFailureID(selected.id); setError(`${selected.title}: ${message}`); }
              else {
                setOverviewFailureID(current => current === selected.id ? "" : current);
                setError(current => current.startsWith(`${selected.title}: `) ? "" : current);
              }
            }}
            onSaveOverview={input => mutate<Task>(`/v1/tasks/${selected.id}`, "PATCH", input, true)}
            onTabChange={next => {
              if (tab !== next) captureTab();
              setTab(next);
              setInfo("");
              setActivationRequested(false);
            }}
            onMove={column => void move(compactTask(selected, tasks.find(task => task.id === selected.id)?.polling?.rules), column)}
            onSavePR={(url, version) => savePR(selected, url, version)}
            onSavePolling={input => mutate<Task>(`/v1/tasks/${selected.id}`, "PATCH", input)}
            onActivate={async task => {
              const moved = await mutate<Task>(`/v1/tasks/${task.id}/move`, "POST", {
                expected_version: task.version, column: "polling", position: task.position,
              });
              setActivationRequested(false);
              return moved;
            }}
            onLink={(thread_id, expected_version) => mutate<Task>(`/v1/tasks/${selected.id}/chat`, "POST", { expected_version, thread_id })} />
        ) : panel === "details" ? null : panel === "new-task" ? (
          <NewTask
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
        ) : panel === "add-chat" ? (
          <AddChat
            busy={busy}
            onSave={async (thread_id, title) =>
              created(
                await mutate<Task>("/v1/tasks/add-chat", "POST", {
                  thread_id,
                  title,
                }),
              )
            }
          />
        ) : null}
        </div>
      </aside>
    </div>
  );
}
export function TaskExecutionBadge({ task }: { task: Pick<Task, "execution"> }) {
  const label = executionLabel(task);
  return label ? <span className={`pill execution ${label.toLowerCase()}`}>{label}</span> : null;
}

export function TaskInspector({
  task, sourceKind, busy, drag, drafts, tab, tabStage, info, activationRequested,
  onFailure, onSaveOverview, onTabChange, onMove, onSavePR, onSavePolling, onActivate, onLink,
}: {
  task: Task;
  sourceKind?: SourceKind;
  busy: boolean;
  drag?: boolean;
  drafts: Map<string, OverviewDraft>;
  tab: Tab;
  tabStage?: Ref<HTMLDivElement>;
  info?: string;
  activationRequested?: boolean;
  onFailure: (message: string) => void;
  onSaveOverview: (input: unknown) => Promise<Task>;
  onTabChange: (tab: Tab) => void;
  onMove: (column: Column) => void;
  onSavePR: (url: string, version: number) => Promise<Task | Card>;
  onSavePolling: (input: unknown) => Promise<Task>;
  onActivate: (task: Task) => Promise<Task>;
  onLink: (threadID: string, version: number) => Promise<Task>;
}) {
  return <OverviewForm task={task} busy={busy} drafts={drafts} onFailure={onFailure} onSave={onSaveOverview}>
    {({ title, priority, form, feedback, titleText }) => <>
      <div className="detail-heading">
        <h2 className={`detail-title${sourceKind ? " has-origin" : ""}`} aria-label={titleText}>
          {sourceKind && <SourceIcon kind={sourceKind} />}
          {tab === "overview" ? title : <span className="detail-title-text">{titleText}</span>}
        </h2>
        <div className="detail-badges">
          <ChipSelect className="column-select" label="Move task" value={task.column} options={columnOptions} disabled={busy}
            onChange={onMove} />
          <TaskExecutionBadge task={task} />
          {priority}
        </div>
      </div>
      <div className="tabs" role="tablist" data-active={tab}>
        {(["overview", "polling", "history"] as Tab[]).map(
          (t) => (
            <button
              key={t}
              role="tab"
              aria-selected={tab === t}
              onClick={() => onTabChange(t)}
            >
              {t[0].toUpperCase() + t.slice(1)}
            </button>
          ),
        )}
      </div>
      {info && (
        <p className="info-note" role="status">
          {info}
        </p>
      )}
      <div ref={tabStage} className="detail-tab-stage">
        <div className="panel-body">
          {feedback}
          <div hidden={tab !== "overview"}>
            <div className="overview">
              {form}
              <div className="pr-connection">
                <PRControl key={task.id} task={task} busy={busy || !!drag}
                  onSave={task.card_type === "pr" && /^(arcanum_changes|arcanum_review):/.test(task.source_key)
                    ? undefined : onSavePR} />
                <PRStatusBadge task={compactTask(task)} />
              </div>
              {task.card_type === "pr" && task.thread_id && <FixChatName key={`fix-name:${task.id}`} task={task} />}
              <TaskReferences task={task} />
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
    <a className="detail-link" href={safe} target="_blank" rel="noreferrer">
      {label}
      <span>↗</span>
    </a>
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
    {running && <span className="codex-spinner" role="status" aria-label="Codex running" />}
    {!task.thread_id && <span className="codex-add" aria-hidden="true">＋</span>}
  </>;
  return <span className="codex-connection">{task.thread_id
    ? <><a className="card-codex-link card-footer-link" aria-label="Open in Codex ↗" title={running ? "Open in Codex · Running" : "Open in Codex"} href={codexURL(task.thread_id)} draggable={false}>{icon}</a>
      <button className="codex-edit card-footer-link" type="button" aria-label="Edit Codex chat" title="Edit Codex chat" disabled={disabled} onClick={onToggle}><EditIcon /></button></>
    : <button className="card-codex-link card-footer-link codex-unlinked" type="button" aria-label="Link Codex: no chat linked" title="Link Codex" aria-expanded={linking} disabled={disabled}
      onClick={onToggle}>{icon}</button>}</span>;
}
function TaskReferences({ task }: { task: Task }) {
  const genericSource = task.source_url && !arcanumReviewLink(task.source_url);
  if (!genericSource && !task.source_task_id) return null;
  return <ul className="overview-provenance" aria-label="Task references">
    {genericSource && <li><ExternalLink url={task.source_url} label="Open source" /></li>}
    {task.source_task_id && <li><a className="detail-link" href={`?task=${encodeURIComponent(task.source_task_id)}`}>Created by source</a></li>}
  </ul>;
}
function PriorityField({ value, onChange, form, onBlur }: { value: Priority; onChange: (priority: Priority) => void; form?: string; onBlur?: () => void }) {
  if (form) return <div className="field header-priority"><ChipSelect label="Priority" value={value} options={priorityOptions} form={form}
    align="end" onBlur={onBlur} onChange={onChange} /></div>;
  return <Field label="Priority"><select value={value} form={form} onBlur={onBlur} onChange={(e) => onChange(e.target.value as Priority)}>
    <option value="low">↓ Low</option><option value="normal">— Normal</option><option value="high">↑ High</option>
  </select></Field>;
}
function RequestHistory({ task }: { task: Task }) {
  return (
    <section className="summary-block">
      <h3>
        Launch requests <span>{task.requests?.length || 0}</span>
      </h3>
      <p className="note">
        Start, dismiss and retry in the Telegram Control topic.
      </p>
      {task.requests?.map((r) => (
        <div className="request" key={r.id}>
          <div>
            <strong>{r.status.replaceAll("_", " ")}</strong>
            <small>{formatTime(r.created_at)}</small>
          </div>
          {r.target_thread_id && (
            <span className="note">Continues this same chat</span>
          )}
          {r.error_summary && <p className="error-note">{r.error_summary}</p>}
          <details>
            <summary>Frozen prompt</summary>
            <pre>{r.prompt}</pre>
          </details>
        </div>
      ))}
    </section>
  );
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
    <span className="overview-title-size" aria-hidden="true">{title || "\u00a0"}</span>
    <textarea aria-label="Title" form={formID} required rows={1} value={title}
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
    {draft.stale && <p className="readiness-banner">This task changed. Reload latest settings before saving. Your draft has been preserved.</p>}
    {draft.stale && <button type="button" disabled={busy || !!draft.pending} onClick={() => draft.reload()}>Reload latest overview</button>}
    {draft.error ? <p role="alert" className="error-note">{draft.error}</p> : draft.message && <p role="status" className="overview-status">{draft.message}</p>}
    {draft.failed && !draft.stale && <button type="button" disabled={busy || !!draft.pending} onClick={() => draft.enqueue(true)}>Retry overview save</button>}
  </div>;
  const priorityEditor = <PriorityField value={priority} form={formID} onBlur={() => draft.enqueue()} onChange={priority => change({ priority })} />;
  return children({ title: titleEditor, priority: priorityEditor, form, feedback, titleText: title });
}
function History({ task }: { task: Task }) {
  const [events, setEvents] = useState<TaskEvent[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    let current = true;
    api<TaskEvent[]>(`/v1/tasks/${task.id}/events`)
      .then((e) => {
        if (current) setEvents(e);
      })
      .catch((e) => {
        if (current) setError(e.message);
      });
    return () => {
      current = false;
    };
  }, [task.id, task.updated_at]);
  return (
    <>
      {error && (
        <p role="alert" className="error-note">
          {error}
        </p>
      )}
      <h3>Task history</h3>
      <div className="timeline">
        {events.map((e) => (
          <div key={e.id}>
            <i />
            <strong>{e.kind.replaceAll("_", " ")}</strong>
            <small>{formatTime(e.created_at)}</small>
          </div>
        ))}
        {!events.length && <p className="note">No events yet.</p>}
      </div>
      <RequestHistory task={task} />
    </>
  );
}
export function NewTask({
  busy,
  onSave,
}: {
  busy: boolean;
  onSave: (input: unknown) => Promise<void>;
}) {
  const [cardType, setCardType] = useState<"task" | "pr">("task");
  const [sourceURL, setSourceURL] = useState("");
  const [ticket, setTicket] = useState("");
  const ticketRef = useRef("");
  const titleEdited = useRef(false);
  const lookupGeneration = useRef(0);
  const lastLookup = useRef("");
  const submitting = useRef(false);
  useEffect(
    () => () => {
      lookupGeneration.current++;
    },
    [],
  );
  const lookupTicket = async () => {
    const value = ticketRef.current.trim();
    if (!value || titleEdited.current || lastLookup.current === value) return;
    lastLookup.current = value;
    const generation = ++lookupGeneration.current;
    try {
      const issue = await api<{ summary: string; url: string }>(
        "/v1/tracker/lookup",
        "POST",
        { ticket: value },
      );
      if (generation === lookupGeneration.current && !titleEdited.current) {
        setTitle(issue.summary);
        setError("");
      }
    } catch (e) {
      if (generation === lookupGeneration.current) {
        lastLookup.current = "";
        setError((e as Error).message);
      }
    }
  };
  const [title, setTitle] = useState(""),
    [description, setDescription] = useState(""),
    [priority, setPriority] = useState<Priority>("normal"),
    [config, setConfig] = useState(emptyConfig()),
    [error, setError] = useState("");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting.current) return;
    submitting.current = true;
    try {
      await onSave({
        title,
        description,
        priority,
        card_type: cardType,
        ticket_url: cardType === "task" ? ticket : "",
        source_url: cardType === "pr" ? sourceURL : "",
        column: "todo",
        config,
      });
    } catch (err) {
      setError((err as Error).message);
    } finally {
      submitting.current = false;
    }
  };
  return (
    <div className="panel-body">
      <h2>Something to work on</h2>
      <p className="note">New manual tasks start in TODO.</p>
      <form onSubmit={(e) => void submit(e)}>
        <Field label="Card type">
          <ChipSelect
            label="Card type"
            value={cardType}
            options={[
              { value: "task", label: "Task" },
              { value: "pr", label: "PR" },
            ]}
            disabled={busy}
            onChange={(value) => {
              lookupGeneration.current++;
              setCardType(value);
            }}
          />
        </Field>
        {cardType === "pr" && (
          <Field label="Arcanum PR">
            <input
              required
              value={sourceURL}
              onChange={(event) => setSourceURL(event.target.value)}
              placeholder="PR number or URL"
            />
          </Field>
        )}
        {cardType === "task" && (
          <Field label="Tracker ticket">
            <input
              value={ticket}
              placeholder="TASK-42 or Tracker URL"
              onBlur={() => void lookupTicket()}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void lookupTicket();
                }
              }}
              onPaste={(e) => {
                const value = e.clipboardData.getData("text");
                e.preventDefault();
                setTicket(value);
                ticketRef.current = value;
                lookupGeneration.current++;
                lastLookup.current = "";
                if (!titleEdited.current) setTitle("");
                void lookupTicket();
              }}
              onChange={(e) => {
                ticketRef.current = e.target.value;
                setTicket(e.target.value);
                lookupGeneration.current++;
                lastLookup.current = "";
                if (!titleEdited.current) setTitle("");
              }}
            />
          </Field>
        )}
        {cardType === "task" && (
          <button
            type="button"
            onClick={() => {
              lastLookup.current = "";
              void lookupTicket();
            }}
          >
            Load title
          </button>
        )}
        <Field label="Title">
          <input
            required
            value={title}
            onChange={(e) => {
              titleEdited.current = !!e.target.value;
              setTitle(e.target.value);
            }}
            placeholder="Give your task a name"
          />
        </Field>
        <Field label="Description">
          <textarea
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <PriorityField value={priority} onChange={setPriority} />
        <PromptFields value={config} onChange={setConfig} />
        {error && (
          <p role="alert" className="error-note">
            {error}
          </p>
        )}
        <button className="primary" disabled={busy}>
          Create task
        </button>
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
export function AddChat({
  busy,
  onSave,
}: {
  busy: boolean;
  onSave: (thread: string, title: string) => Promise<void>;
}) {
  const [thread, setThread] = useState(""),
    [title, setTitle] = useState(""),
    [list, setList] = useState<{ id: string; title?: string; name?: string }[]>(
      [],
    ),
    [cursor, setCursor] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async (next = "") => {
    try {
      const payload = await api<{
        threads?: { id: string; title?: string; name?: string }[];
        data?: { id: string; title?: string; name?: string }[];
        nextCursor?: string;
        next_cursor?: string;
      }>(`/v1/threads?limit=100&cursor=${encodeURIComponent(next)}`);
      setList((old) =>
        next
          ? [...old, ...(payload.threads || payload.data || [])]
          : payload.threads || payload.data || [],
      );
      setCursor(payload.next_cursor || payload.nextCursor || "");
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const id = parseThreadID(thread);
      if (!id) throw new Error("Enter a thread ID or a codex://threads link.");
      await onSave(id, title);
    } catch (e) {
      setError((e as Error).message);
    }
  };
  return (
    <div className="panel-body">
      <h2>Bring a chat here</h2>
      <p className="note">
        Links an existing Codex chat in TODO. Adding the same chat again opens
        its existing card.
      </p>
      <form onSubmit={(e) => void submit(e)}>
        <Field label="Recent chats">
          <select
            value={list.some((t) => t.id === thread) ? thread : ""}
            onChange={(e) => {
              const t = list.find((t) => t.id === e.target.value);
              setThread(e.target.value);
              setTitle(t?.title || t?.name || "");
            }}
          >
            <option value="">Choose a chat</option>
            {list.map((t) => (
              <option key={t.id} value={t.id}>
                {t.title || t.name || t.id}
              </option>
            ))}
          </select>
        </Field>
        {cursor && (
          <button type="button" onClick={() => void load(cursor)}>
            Load more chats
          </button>
        )}
        <Field
          label="Thread ID"
          hint="Paste a thread ID or a codex://threads link."
        >
          <input
            required
            value={thread}
            onChange={(e) => setThread(e.target.value)}
          />
        </Field>
        <Field label="Card title">
          <input
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Use chat title"
          />
        </Field>
        {error && (
          <p role="alert" className="error-note">
            {error}
          </p>
        )}
        <button className="primary" disabled={busy}>
          Add chat to TODO
        </button>
      </form>
    </div>
  );
}
