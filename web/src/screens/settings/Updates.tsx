import { useEffect, useState } from "react";
import { api } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { useDrawerButton } from "../../app/Shell";
import { useI18n } from "../../i18n";
import { Button, ListGroup, ListRow, ScreenHeader } from "../../ui/primitives";

type UpdateInfo = components["schemas"]["UpdateInfo"];
export function Updates() {
  const { t } = useI18n();
  const [info, setInfo] = useState<UpdateInfo | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const load = () => api<UpdateInfo>("/update").then(setInfo, (e: unknown) => setError(e instanceof Error ? e.message : t.error.unreachable));
  useEffect(() => { void load(); }, [t]);
  const apply = async (rollback: boolean) => {
    setError(null); setMessage(null);
    try { await api(`/update${rollback ? "/rollback" : ""}`, { method: "POST", body: { confirmed: true } }); setMessage(t.settings.updateStarted); }
    catch (e) { setError(e instanceof Error ? e.message : t.error.unreachable); }
  };
  return <><ScreenHeader menuButton={useDrawerButton()} title={t.settings.sections.updates} /><div className="page settings-page">
    <ListGroup><ListRow label={t.pi} value={<span className="mono">{info?.hubVersion}</span>} /><ListRow label={t.pc} value={<span className="mono">{info?.agentVersion}</span>} /><ListRow label={t.settings.latest} value={<span className="mono">{info?.latestVersion ?? t.settings.unavailable}</span>} /></ListGroup>
    <Button onClick={() => void load()}>{t.settings.checkUpdates}</Button>
    {info?.latestVersion && info.latestVersion !== info.hubVersion && <ConfirmAction label={t.settings.applyUpdate} title={t.settings.applyUpdate} body={t.settings.updateBody} onConfirm={() => void apply(false)} />}
    {info?.rollbackAvailable && <ConfirmAction label={t.settings.rollback} title={t.settings.rollback} body={t.settings.updateBody} onConfirm={() => void apply(true)} />}
    {error && <p role="alert" className="alert">{error}</p>}{message && <p role="status" className="meta">{message}</p>}
  </div></>;
}
