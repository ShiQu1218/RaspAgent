import { useEffect, useState } from "react";
import { api } from "../../api/client";
import { ConfirmAction } from "../../app/ConfirmAction";
import { useDrawerButton } from "../../app/Shell";
import { fill, useI18n } from "../../i18n";
import { Button, Field, ScreenHeader } from "../../ui/primitives";

export function History() {
  const { t } = useI18n();
  const [days, setDays] = useState<number | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => { api<{ retentionDays: number }>("/settings/history").then((v) => setDays(v.retentionDays), () => setError(t.error.unreachable)); }, [t]);
  const act = async (fn: () => Promise<unknown>) => {
    setError(null); setMessage(null);
    try { await fn(); setMessage(t.settings.saved); }
    catch (e) { setError(e instanceof Error ? e.message : t.error.unreachable); }
  };
  return <><ScreenHeader menuButton={useDrawerButton()} title={t.settings.sections.history} /><div className="page settings-page">
    <Field label={t.settings.retention}><select className="input" value={days ?? ""} disabled={days === null} onChange={(e) => setDays(Number(e.target.value))}>{[30, 90, 365, 0].map((v) => <option key={v} value={v}>{v ? fill(t.settings.days, { days: String(v) }) : t.settings.forever}</option>)}</select></Field>
    <Button disabled={days === null} onClick={() => void act(() => api("/settings/history", { method: "PUT", body: { retentionDays: days } }))}>{t.save}</Button>
    <ConfirmAction label={t.settings.deleteHistory} title={t.settings.deleteHistory} body={t.settings.deleteHistoryBody} onConfirm={() => void act(() => api("/work", { method: "DELETE" }).then(() => window.dispatchEvent(new Event("work-changed"))))} />
    {error && <p className="alert" role="alert">{error}</p>}{message && <p className="meta" role="status">{message}</p>}
  </div></>;
}
