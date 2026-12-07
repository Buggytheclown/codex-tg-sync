import { Button } from "@gravity-ui/uikit";
import { useState } from "react";

export function LaunchApproval({ onApprove, onError, disabled }: {
  onApprove: () => Promise<void>;
  onError: (message: string) => void;
  disabled?: boolean;
}) {
  const [sending, setSending] = useState(false);
  return <Button type="button" size="s" view="action" disabled={disabled || sending} title="Awaiting approval"
    onClick={async () => {
      setSending(true);
      onError("");
      try { await onApprove(); }
      catch (error) { onError((error as Error).message); }
      finally { setSending(false); }
    }}>{sending ? "Approving…" : "Approve"}</Button>;
}
