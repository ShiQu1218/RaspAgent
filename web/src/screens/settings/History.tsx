import { SettingsHeader } from "./SettingsHeader";
import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../../api/client";
import { ConfirmAction } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { Button, Field } from "../../ui/primitives";
import { workHref } from "../../app/routes";
import { hasEnded, workChanged, type Schemas, type Work } from "../work/data";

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
  return <><SettingsHeader title={t.settings.sections.history} /><div className="page settings-page">
    <Field label={t.settings.retention}><select className="input" value={days ?? ""} disabled={days === null} onChange={(e) => setDays(Number(e.target.value))}>{[30, 90, 365, 0].map((v) => <option key={v} value={v}>{v ? fill(t.settings.days, { days: String(v) }) : t.settings.forever}</option>)}</select></Field>
    <Button disabled={days === null} onClick={() => void act(() => api("/settings/history", { method: "PUT", body: { retentionDays: days } }))}>{t.save}</Button>
    <ConfirmAction label={t.settings.deleteHistory} title={t.settings.deleteHistory} body={t.settings.deleteHistoryBody} onConfirm={() => void act(() => api("/work", { method: "DELETE" }).then(workChanged))} />
    {error && <p className="alert" role="alert">{error}</p>}{message && <p className="meta" role="status">{message}</p>}
    <HistoryList />
  </div></>;
}

function HistoryList() {
  const { t, lang } = useI18n();
  const [records, setRecords] = useState<Work[] | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [loadError, setLoadError] = useState(false);
  const generation = useRef(0);
  const load = useCallback(async (before: string | null) => {
    const request = ++generation.current;
    setLoading(true); setLoadError(false);
    try {
      const page = await api<Schemas["WorkPage"]>(`/work?limit=30${before ? `&before=${encodeURIComponent(before)}` : ""}`);
      if (request !== generation.current) return;
      setRecords((current) => before ? [...(current ?? []), ...page.items.filter((item) => !current?.some((record) => record.id === item.id))] : page.items);
      setCursor(page.nextBefore);
    } catch {
      if (request === generation.current) setLoadError(true);
    } finally {
      if (request === generation.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    const refresh = () => { void load(null); };
    refresh();
    window.addEventListener("work-changed", refresh);
    return () => { generation.current++; window.removeEventListener("work-changed", refresh); };
  }, [load]);
  const remove = async (id: string) => {
    setDeleting(true); setError(null);
    try { await api(`/work/${encodeURIComponent(id)}`, { method: "DELETE" }); workChanged(); }
    catch (error) { setError(error instanceof Error ? error.message : t.error.unreachable); }
    finally { setDeleting(false); }
  };
  return <section className="settings-stack" aria-label={t.history.title}>
    <h2 className="section-title">{t.history.title}</h2>
    {(error || loadError) && <p className="alert" role="alert">{error || t.work.loadFailed}</p>}
    {loadError && <Button disabled={loading} onClick={() => void load(cursor)}>{t.action.retry}</Button>}
    {records?.length === 0 && <p className="meta">{t.history.empty}</p>}
    <ul className="list-group" aria-busy={loading}>
      {records?.map((record) => <li className="list-row settings-stack" key={record.id} data-testid="history-row">
        <a href={workHref(record.id)}>{record.title || record.agentName}</a>
        <p className="meta">{[record.agentName, record.modelId, hasEnded(record) ? t.history.ended : t.shell.inProgress].filter(Boolean).join(" · ")}</p>
        <time className="meta" dateTime={record.updatedAt}>{new Date(record.updatedAt).toLocaleString(lang)}</time>
        {hasEnded(record) && <ConfirmAction label={t.history.delete} title={t.history.delete} body={fill(t.history.deleteBody, { title: record.title || record.agentName })} disabled={deleting || loading} onConfirm={() => void remove(record.id)} />}
      </li>)}
    </ul>
    {cursor && !loadError && <Button disabled={loading} onClick={() => void load(cursor)}>{t.work.showMore}</Button>}
  </section>;
}
