import { useId, useRef } from "react";
import { useI18n } from "../i18n";

interface Props {
  label: string;
  title: string;
  body: string;
  className?: string;
  disabled?: boolean;
  testId?: string;
  onConfirm: () => void;
}

export function ConfirmAction({ label, title, body, className, disabled, testId, onConfirm }: Props) {
  const { t } = useI18n();
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  return (
    <>
      <button
        type="button"
        className={className}
        disabled={disabled}
        data-testid={testId}
        onClick={() => dialog.current?.showModal()}
      >
        {label}
      </button>
      <dialog ref={dialog} className="sheet" aria-labelledby={titleId}>
        <h2 id={titleId}>{title}</h2>
        <p>{body}</p>
        <div className="sheet-actions">
          <button type="button" className="button" autoFocus onClick={() => dialog.current?.close()}>
            {t.action.cancel}
          </button>
          <button
            type="button"
            className="button danger"
            onClick={() => {
              dialog.current?.close();
              onConfirm();
            }}
          >
            {label}
          </button>
        </div>
      </dialog>
    </>
  );
}
