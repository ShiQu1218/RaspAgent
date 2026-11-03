import { Button } from "../ui/primitives";
import { Sheet } from "../ui/Sheet";
import { useEffect, useState, type ReactNode } from "react";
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
  const [trigger] = useState(() => document.activeElement instanceof HTMLElement ? document.activeElement : null);
  useEffect(() => () => trigger?.focus(), [trigger]);
  return <Sheet title={title} onClose={onCancel}>
    {children}
    <div className="sheet-actions">
      <Button autoFocus onClick={onCancel}>{t.action.cancel}</Button>
      <Button variant={danger ? "danger" : "primary"} onClick={onConfirm}>{confirmLabel}</Button>
    </div>
  </Sheet>;
}

interface ActionProps {
  label: string;
  title: string;
  body: string;
  disabled?: boolean;
  testId?: string;
  onConfirm: () => void;
}

export function ConfirmAction({ label, title, body, disabled, testId, onConfirm }: ActionProps) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button type="button" variant="danger" disabled={disabled} data-testid={testId} onClick={() => setOpen(true)}>
        {label}
      </Button>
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
