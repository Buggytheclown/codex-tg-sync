import { Tooltip } from "@gravity-ui/uikit";

export function BoardBrand({ connected, issues = [] }: { connected: boolean; issues?: string[] }) {
  const status = issues.length ? "warning" : connected ? "connected" : "connecting";
  const label = issues.length ? "Board sync needs attention" : connected ? "Board sync connected" : "Connecting to board sync";
  return (
    <div className="brand">
      <span className="brand-mark" aria-hidden="true">c</span>
      <strong>Codex</strong>
      <Tooltip
        placement="bottom-start"
        openDelay={250}
        closeDelay={300}
        className="board-sync-tooltip"
        content={issues.length ? <ul>{issues.map(issue => <li key={issue}>{issue}</li>)}</ul> : label}
      >
        <span className="board-sync-status" data-status={status} role="img" aria-label={label} tabIndex={0}>
          <span className="connection-dot" />
        </span>
      </Tooltip>
    </div>
  );
}
