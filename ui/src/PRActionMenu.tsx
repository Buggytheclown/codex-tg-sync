import FilePlus from "@gravity-ui/icons/FilePlus";
import Gear from "@gravity-ui/icons/Gear";
import Play from "@gravity-ui/icons/Play";
import Plus from "@gravity-ui/icons/Plus";
import { Button, Menu } from "@gravity-ui/uikit";
import { useRef, useState } from "react";
import type { PRProcess } from "./PRProcessDialog";

export function PRActionMenu({ pr, disabled, loadProcesses, onRun, onConfigure, onAddTask }: {
  pr: string;
  disabled?: boolean;
  loadProcesses: () => Promise<PRProcess[]>;
  onRun: (process: PRProcess) => void;
  onConfigure: (processes?: Promise<PRProcess[]>) => void;
  onAddTask: () => void;
}) {
  const [processes, setProcesses] = useState<PRProcess[]>();
  const [error, setError] = useState("");
  const pending = useRef<Promise<PRProcess[]> | null>(null);

  function load() {
    if (pending.current) return;
    setProcesses(undefined);
    setError("");
    const request = loadProcesses();
    pending.current = request;
    void request.then(setProcesses, error => setError((error as Error).message)).finally(() => { pending.current = null; });
  }

  return <Menu size="l" className="pr-action-menu" disabled={disabled} aria-label={`Actions for PR #${pr}`}
    onOpenChange={open => { if (open) load(); }} trigger={
      <Button view="flat-secondary" size="xs" disabled={disabled} className="pr-actions-trigger"
        aria-label={`Actions for PR #${pr}`} title="PR actions"><Button.Icon><Plus /></Button.Icon></Button>
    }>
    {processes?.length ? <>
      <div className="pr-action-menu-heading" aria-hidden="true">Run process</div>
      {processes.map(process => <Menu.Item key={process.id} icon={<Play />} title={process.name}
        onClick={() => onRun(process)}>{process.name}</Menu.Item>)}
    </> : <Menu.Item disabled title={error || undefined}>
      {error ? "Processes unavailable" : processes ? "No processes configured" : "Loading processes…"}
    </Menu.Item>}
    <Menu.Divider />
    <Menu.Item icon={<FilePlus />} onClick={onAddTask}>Add task</Menu.Item>
    <Menu.Item icon={<Gear />} onClick={() => onConfigure(pending.current ?? (processes && Promise.resolve(processes)))}>
      Configure processes
    </Menu.Item>
  </Menu>;
}
