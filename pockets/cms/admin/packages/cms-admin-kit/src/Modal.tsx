// A native modal <dialog> (Modern Web Guidance "dialog", Rule 1): opened with
// showModal(), named by its level-1 title, closed by Esc or its buttons. The
// browser handles focus containment and returns focus to the invoker. Mark
// the control that should take focus on open with data-autofocus.
//
// Kit editors sit inside the host's entry <form>, so a dialog holds no <form>
// of its own (forms cannot nest): its buttons are type="button" and close it
// through useModalClose(), and Enter in one of its inputs never submits the
// host's form.

import { createContext, useContext, useEffect, useId, useRef, type KeyboardEvent, type ReactNode } from "react";

const CloseContext = createContext<(returnValue: string) => void>(() => {});

/** Closes the enclosing Modal with a return value ("" means dismissed). */
export function useModalClose(): (returnValue: string) => void {
  return useContext(CloseContext);
}

export interface ModalProps {
  open: boolean;
  title: string;
  /** Called with the dialog's return value ("" when dismissed without a choice). */
  onClose(returnValue: string): void;
  children: ReactNode;
  className?: string;
}

export function Modal({ open, title, onClose, children, className }: ModalProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  // A close through a button tells the owner at once; the dialog's "close"
  // event fires a task later, and a reopen that lands in between would be lost
  // (open is still true, so the owner's state never changes). The event covers
  // Esc and other close requests, which carry no value.
  // close() queues exactly one "close" event, which consumes the flag.
  const notified = useRef(false);

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) {
      d.showModal();
      // React's autoFocus runs before showModal(), when the dialog cannot take
      // focus, so the dialog focuses its data-autofocus control itself.
      d.querySelector<HTMLElement>("[data-autofocus]")?.focus();
    }
    if (!open && d.open) d.close();
  }, [open]);

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    const handle = () => {
      if (notified.current) {
        notified.current = false;
        return;
      }
      onCloseRef.current("");
    };
    d.addEventListener("close", handle);
    return () => d.removeEventListener("close", handle);
  }, []);

  const close = (v: string) => {
    const d = ref.current;
    if (!d?.open) return;
    notified.current = true;
    d.close();
    onCloseRef.current(v);
  };
  const blockImplicitSubmit = (e: KeyboardEvent<HTMLDialogElement>) => {
    if (e.key === "Enter" && e.target instanceof HTMLInputElement) e.preventDefault();
  };

  return (
    <dialog ref={ref} aria-labelledby={titleId} className={["gp-dialog", className].filter(Boolean).join(" ")} onKeyDown={blockImplicitSubmit}>
      <h1 id={titleId} className="gp-dialog__title">{title}</h1>
      <CloseContext.Provider value={close}>{open && children}</CloseContext.Provider>
    </dialog>
  );
}

/** A button that closes the enclosing Modal with value. */
export function CloseButton({ value, className, children, autoFocusOnOpen }: { value: string; className?: string; children: ReactNode; autoFocusOnOpen?: boolean }) {
  const close = useModalClose();
  return (
    <button type="button" className={className ?? "gp-button"} data-autofocus={autoFocusOnOpen ? "" : undefined} onClick={() => close(value)}>
      {children}
    </button>
  );
}

export interface ConfirmProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel: string;
  onClose(confirmed: boolean): void;
}

/** A destructive confirmation. Cancel is the default focus, the safe choice. */
export function Confirm({ open, title, message, confirmLabel, onClose }: ConfirmProps) {
  return (
    <Modal open={open} title={title} onClose={(v) => onClose(v === "confirm")}>
      <p>{message}</p>
      <div className="gp-dialog__actions">
        <CloseButton value="confirm" className="gp-button gp-button--danger">{confirmLabel}</CloseButton>
        <CloseButton value="" autoFocusOnOpen>Cancel</CloseButton>
      </div>
    </Modal>
  );
}
