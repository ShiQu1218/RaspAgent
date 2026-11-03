import { useI18n } from "../../i18n";
import { Alert, Button, Gauge } from "../../ui/primitives";

type TransferStatus = { phase: string; name?: string; percent?: number; message?: string; retry?: () => void };
export function TransferTray({ status, onCancel }: { status: TransferStatus; onCancel: () => void }) {
  const { t } = useI18n();
  if (!["sending", "done", "failed"].includes(status.phase)) return null;
  return <section className="transfer-tray" aria-label={t.files.transfers}>
    {status.phase === "sending" && <><div role="status"><Gauge label={status.name ?? ""} percent={status.percent ?? 0} value={`${status.percent ?? 0}%`} /></div><Button onClick={onCancel}>{t.action.cancel}</Button></>}
    {status.phase === "done" && <p className="meta" role="status" data-testid="upload-status">{status.message}</p>}
    {status.phase === "failed" && <><Alert tone="danger">{status.message}</Alert>{status.retry && <Button onClick={status.retry}>{t.files.retry}</Button>}</>}
  </section>;
}
