import { useRef, useState } from "react";
import { TaskCard } from "../App";
import { emptyConfig, taskSourceKind } from "../model";
import type { TaskCard as Card } from "../model";

export function CardSample({ initial, saving = false, selected = false, failOnce = false }: { initial: Card; saving?: boolean; selected?: boolean; failOnce?: boolean }) {
  const [task, setTask] = useState(initial);
  const [active, setActive] = useState(selected);
  const rejectTicket = useRef(failOnce);
  const rejectChat = useRef(failOnce);
  return (
    <TaskCard task={task} selected={active} saving={saving} controlsDisabled={saving}
      sourceKind={taskSourceKind(task)} onMove={column => setTask(current => ({ ...current, column }))}
      onSelect={() => setActive(!active)} onPriority={async priority => setTask(current => ({ ...current, priority }))}
      onTicket={async (ticket_url, version) => {
        if (rejectTicket.current) { rejectTicket.current = false; throw new Error("The demo ticket could not be saved. Try again."); }
        const updated = { ...task, ticket_url, version: version + 1 };
        setTask(updated);
        return updated;
      }}
      onLink={async (thread_id, version) => {
        if (rejectChat.current) { rejectChat.current = false; throw new Error("The demo chat could not be linked. Try again."); }
        const updated = { ...task, thread_id, version: version + 1 };
        setTask(updated);
        return { ...updated, config: emptyConfig(), polling: undefined, requests: [] };
      }} />
  );
}
