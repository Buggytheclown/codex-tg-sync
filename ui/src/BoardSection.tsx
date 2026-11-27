import Gear from "@gravity-ui/icons/Gear";
import { Button, Icon } from "@gravity-ui/uikit";
import type { ReactNode } from "react";
import { PausedWatchMarker, boardSectionLabels, type BoardSectionID } from "./PersonalPRBoard";

function boardScrollRoot(section: Element) {
  const board = section.closest<HTMLElement>(".board");
  return board && getComputedStyle(board).overflowY === "auto" ? board : null;
}

function scrollUp(root: HTMLElement | null, delta: number) {
  if (delta >= 0) return;
  if (root) root.scrollTop += delta;
  else window.scrollBy({ top: delta, behavior: "instant" });
}

export function BoardSection({ id, count, notice, pausedWatch, collapsed, disabled, onToggle, settings, children }: {
  id: BoardSectionID;
  count: number;
  notice?: string;
  pausedWatch?: boolean;
  collapsed: boolean;
  disabled: boolean;
  onToggle: () => void;
  settings?: { label: string; open: (trigger: HTMLButtonElement) => void };
  children: ReactNode;
}) {
  const label = boardSectionLabels[id];
  const titleID = `board-section-${id}-title`;
  const countID = `board-section-${id}-count`;
  const bodyID = `board-section-${id}-body`;
  const unit = id === "unlinked" ? "card" : "PR lane";
  const watchHint = pausedWatch ? "PR watch paused in this section. Follow the pause marker to the card." : undefined;
  return <section className={`board-section${id === "unlinked" ? " pr-lane-unlinked" : ""}`}
    aria-labelledby={titleID} data-section={id} data-sticky={!collapsed && count > 0}>
    <h2 className="board-section-heading">
      <button type="button" aria-expanded={!collapsed} aria-controls={bodyID}
        aria-labelledby={titleID} aria-describedby={countID} disabled={disabled}
        onClick={event => {
          if (!collapsed) {
            const section = event.currentTarget.closest(".board-section")!;
            const root = boardScrollRoot(section);
            scrollUp(root, section.getBoundingClientRect().top - (root?.getBoundingClientRect().top || 0));
          }
          event.currentTarget.focus({ preventScroll: true });
          onToggle();
        }}>
        {watchHint && <PausedWatchMarker hint={watchHint} />}
        <span className="pr-lane-chevron" aria-hidden="true" />
        <span id={titleID}>{label}</span>
        {notice && <span className="board-section-notice">{notice}</span>}
        <span className="board-section-divider" aria-hidden="true" />
        <span className="count board-section-count" aria-hidden="true">{notice ? "—" : count}</span>
        <span id={countID} hidden>{notice ? `Count unknown. ${notice}` : `${count} ${unit}${count === 1 ? "" : "s"}`}{watchHint && `. ${watchHint}`}</span>
      </button>
      {settings && <Button type="button" view="flat" size="s" className="board-section-settings"
        aria-label={settings.label} title={settings.label} disabled={disabled}
        onClick={event => settings.open(event.currentTarget)}>
        <Icon data={Gear} size={16} />
      </Button>}
    </h2>
    <div id={bodyID} className="board-section-body" inert={collapsed} aria-hidden={collapsed || undefined}
      onFocus={event => {
        const section = event.currentTarget.parentElement!;
        if (section.dataset.sticky !== "true") return;
        const heading = section.firstElementChild!.getBoundingClientRect();
        if (heading.top <= section.getBoundingClientRect().top + 2) return;
        scrollUp(boardScrollRoot(section), event.target.getBoundingClientRect().top - heading.bottom - 4);
      }}>
      <div className="board-section-body-inner">{children}</div>
    </div>
  </section>;
}
