import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../i18n";

interface DialogProps {
  title: string;
  children: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

/** A modal sheet that exists only while a decision is pending. */
export function ConfirmDialog({ title, children, confirmLabel, danger, onConfirm, onCancel }: DialogProps) {
  const { t } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal();
  }, []);
  return (
    <dialog ref={dialog} className="sheet" aria-labelledby={titleId} onCancel={onCancel}>
      <h2 id={titleId}>{title}</h2>
      {children}
      <div className="sheet-actions">
        <button type="button" className="button" autoFocus onClick={onCancel}>
          {t.action.cancel}
        </button>
        <button type="button" className={danger ? "button danger" : "button primary"} onClick={onConfirm}>
          {confirmLabel}
        </button>
      </div>
    </dialog>
  );
}

interface ActionProps {
  label: string;
  title: string;
  body: string;
  className?: string;
  disabled?: boolean;
  testId?: string;
  onConfirm: () => void;
}

export function ConfirmAction({ label, title, body, className, disabled, testId, onConfirm }: ActionProps) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className={className} disabled={disabled} data-testid={testId} onClick={() => setOpen(true)}>
        {label}
      </button>
      {open && (
        <ConfirmDialog
          title={title}
          confirmLabel={label}
          danger
          onCancel={() => setOpen(false)}
          onConfirm={() => {
            setOpen(false);
            onConfirm();
          }}
        >
          <p>{body}</p>
        </ConfirmDialog>
      )}
    </>
  );
}
