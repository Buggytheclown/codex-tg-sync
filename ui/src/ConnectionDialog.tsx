import { Button, Dialog } from "@gravity-ui/uikit";
import { useId, useRef } from "react";
import type { FormEventHandler, ReactNode } from "react";

export function ConnectionDialog({ title, taskTitle, busy, onClose, onSubmit, submitLabel, submitDisabled, secondaryAction, children }: {
  title: string; taskTitle: string; busy: boolean;
  onClose: () => void; onSubmit: FormEventHandler<HTMLFormElement>;
  submitLabel: string; submitDisabled?: boolean; secondaryAction?: ReactNode; children: ReactNode;
}) {
  const input = useRef<HTMLInputElement>(null);
  const heading = useId();
  const description = useId();
  return <Dialog open initialFocus={input} fullWidth maxWidth="s" className="connection-dialog" modalClassName="board-modal"
    aria-labelledby={heading} aria-describedby={description} hasCloseButton={false}
    disableOutsideClick disableEscapeKeyDown={busy} onOpenChange={open => { if (!open && !busy) onClose(); }}>
    <Dialog.Header as="h2" id={heading} caption={title} />
    <Dialog.Body>
      <p className="connection-task" id={description}>{taskTitle}</p>
      <form ref={form => { input.current = form?.querySelector("input") ?? null; }} onSubmit={onSubmit}>
        {children}
        <div className="connection-actions">
          <Button view="flat" type="button" disabled={busy} onClick={onClose}>Cancel</Button>
          {secondaryAction}
          <Button view="action" type="submit" disabled={busy || submitDisabled}>{submitLabel}</Button>
        </div>
      </form>
    </Dialog.Body>
  </Dialog>;
}
