import FilePlus from "@gravity-ui/icons/FilePlus";
import Gear from "@gravity-ui/icons/Gear";
import Play from "@gravity-ui/icons/Play";
import Plus from "@gravity-ui/icons/Plus";
import { Button, Menu } from "@gravity-ui/uikit";
import { useRef, useState } from "react";
import type { PRProcess, PRProcessCatalog } from "./PRProcessDialog";

export function PRActionMenu({ pr, disabled, loadProcesses, onRun, onConfigure, onAddTask }: {
  pr: string;
  disabled?: boolean;
  loadProcesses: () => Promise<PRProcessCatalog>;
  onRun: (process: PRProcess) => void;
  onConfigure: (processes?: Promise<PRProcessCatalog>) => void;
  onAddTask: () => void;
}) {
  const [catalog, setCatalog] = useState<PRProcessCatalog>();
  const processes = catalog?.processes;
  const [error, setError] = useState("");
  const pending = useRef<Promise<PRProcessCatalog> | null>(null);

  function load() {
    if (pending.current) return;
    setCatalog(undefined);
    setError("");
    const request = loadProcesses();
    pending.current = request;
    void request.then(setCatalog, error => setError((error as Error).message)).finally(() => { pending.current = null; });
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
    <Menu.Item icon={<Gear />} onClick={() => onConfigure(pending.current ?? (catalog && Promise.resolve(catalog)))}>
      Configure processes
    </Menu.Item>
  </Menu>;
}
