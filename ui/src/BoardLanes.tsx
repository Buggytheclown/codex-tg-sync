import { motionTiming } from "./motionTiming";
import { useCallback, useLayoutEffect, useRef, useState, type ReactNode } from "react";

type Lane = { id: string; content: ReactNode };
type LaneRow = Lane & { visible: boolean; enter: boolean; hideDuringExit?: boolean };
type HeightAnimation = { animation: Animation; from: number; to: number };

function canAnimate() {
  return typeof HTMLElement.prototype.animate === "function" &&
    !window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
}

function reconcileRows(previous: LaneRow[], lanes: Lane[], animate: boolean, moved?: (id: string) => boolean): LaneRow[] {
  const previousIDs = new Set(previous.map(row => row.id));
  const next = lanes.map(lane => ({ ...lane, visible: true, enter: animate && !previousIDs.has(lane.id) }));
  if (!animate) return next;

  // Keep each departing row before its next surviving neighbor until it shrinks to zero.
  const present = new Set(lanes.map(lane => lane.id));
  const before = new Map<string, LaneRow[]>();
  let departing: LaneRow[] = [];
  for (const row of previous) {
    if (!present.has(row.id)) {
      departing.push({ ...row, visible: false, hideDuringExit: row.hideDuringExit || moved?.(row.id) });
    } else if (departing.length) {
      before.set(row.id, departing);
      departing = [];
    }
  }
  return [...next.flatMap(row => [...(before.get(row.id) || []), row]), ...departing];
}

function LaneSlot({ row, onExit }: { row: LaneRow; onExit: (id: string) => void }) {
  const { id, visible, content } = row;
  const node = useRef<HTMLDivElement>(null);
  const running = useRef<HeightAnimation | null>(null);
  const entered = useRef(false);
  const enterOnMount = useRef(row.enter);

  useLayoutEffect(() => {
    const slot = node.current!;
    const firstRender = !entered.current;
    entered.current = true;
    if (firstRender && !enterOnMount.current) return;
    const previous = running.current;
    const progress = previous?.animation.effect?.getComputedTiming().progress ?? 0;
    const from = previous ? previous.from + (previous.to - previous.from) * progress : Number(!visible);
    previous?.animation.cancel();
    running.current = null;
    slot.classList.remove("pr-lane-slot-moving");
    const to = Number(visible);
    if (!canAnimate() || from === to) {
      if (!visible) onExit(id);
      return;
    }

    // Fractional tracks follow the current content height during concurrent
    // disclosure or data updates. A fixed pixel target can jump on completion.
    slot.classList.add("pr-lane-slot-moving");
    const current = slot.animate([{ gridTemplateRows: `${from}fr` }, { gridTemplateRows: `${to}fr` }], {
      ...motionTiming(slot, "expand", "expand"), fill: "both",
    });
    running.current = { animation: current, from, to };
    current.onfinish = () => {
      if (running.current?.animation !== current) return;
      if (!visible) {
        onExit(id);
        return;
      }
      slot.classList.remove("pr-lane-slot-moving");
      running.current = null;
      current.cancel();
    };
  }, [id, visible, onExit]);

  useLayoutEffect(() => () => {
    running.current?.animation.cancel();
    running.current = null;
    entered.current = false;
  }, []);

  return <div className="pr-lane-slot" ref={node} inert={!visible} aria-hidden={visible ? undefined : true}
    data-moved={row.hideDuringExit || undefined}>
    <div className="pr-lane-slot-inner">{content}</div>
  </div>;
}

export function BoardLanes({ lanes, moved }: { lanes: Lane[]; moved?: (id: string) => boolean }) {
  const [state, setState] = useState(() => ({ lanes, rows: lanes.map(lane => ({ ...lane, visible: true, enter: false })) }));
  if (state.lanes !== lanes) {
    setState({ lanes, rows: reconcileRows(state.rows, lanes, canAnimate(), moved) });
  }
  const removeExited = useCallback((id: string) => {
    setState(current => ({ ...current, rows: current.rows.filter(row => row.id !== id || row.visible) }));
  }, []);
  return <>{state.rows.map(row => <LaneSlot key={row.id} row={row} onExit={removeExited} />)}</>;
}
