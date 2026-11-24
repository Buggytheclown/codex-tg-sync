import { Dialog } from "@gravity-ui/uikit";
import { useId, useRef } from "react";
import type { FormEventHandler, ReactNode } from "react";

export function ConnectionDialog({ title, taskTitle, busy, onClose, onSubmit, children }: {
  title: string; taskTitle: string; busy: boolean; onClose: () => void; onSubmit: FormEventHandler<HTMLFormElement>; children: ReactNode;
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
      </form>
    </Dialog.Body>
  </Dialog>;
}
