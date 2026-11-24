import { useState } from "react";
import { TaskCard } from "../App";
import { emptyConfig, taskSourceKind } from "../model";
import type { TaskCard as Card } from "../model";

export function CardSample({ initial, saving = false, selected = false }: { initial: Card; saving?: boolean; selected?: boolean }) {
  const [task, setTask] = useState(initial);
  const [active, setActive] = useState(selected);
  return <div style={{ width: "var(--story-card-width)", maxWidth: "100%" }}>
    <TaskCard task={task} selected={active} saving={saving} controlsDisabled={saving}
      sourceKind={taskSourceKind(task)}
      onSelect={() => setActive(!active)} onPriority={async priority => setTask(current => ({ ...current, priority }))}
      onTicket={async (ticket_url, version) => {
        const updated = { ...task, ticket_url, version: version + 1 };
        setTask(updated);
        return updated;
      }}
      onLink={async (thread_id, version) => {
        const updated = { ...task, thread_id, version: version + 1 };
        setTask(updated);
        return { ...updated, config: emptyConfig(), polling: undefined, requests: [] };
      }} />
  </div>;
}
