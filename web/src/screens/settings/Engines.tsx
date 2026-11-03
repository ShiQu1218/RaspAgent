import { useRoute } from "../../app/routes";
import { Button, ScreenHeader } from "../../ui/primitives";
import { useDrawerButton } from "../../app/Shell";
import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { EngineForm } from "./EngineForm";

type Engine = components["schemas"]["Engine"];

const POLL_MS = 3000;

function EngineRow({ engine, onChanged, onEdit }: { engine: Engine; onChanged: () => void; onEdit: () => void }) {
  const { t } = useI18n();
  const e = t.engines;
  const pcReady = usePcReady();
  const [logs, setLogs] = useState<string[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const reachable = engine.host === "pi" || pcReady;
  const state = engine.status.state;
  const running = state === "ready" || state === "starting";

  const act = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setFailure(null);
    try {
      await work();
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
    } finally {
      setBusy(false);
    }
  };
  const path = `/engines/${encodeURIComponent(engine.id)}`;
  const toggleLogs = async () => {
    if (logs) return setLogs(null);
    try {
      setLogs(await api<string[]>(`${path}/logs`));
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
    }
  };

  return (
    <li className="list-row settings-stack" data-testid="engine-row">
      <div className="settings-actions">
        <div>
          <strong>{engine.name}</strong>
          <p className="meta">
            {engine.host === "pc" ? e.form.hostPc : e.form.hostPi}
          </p>
        </div>
        <span className="meta mono">{e.state[state]}</span>
      </div>
      {engine.status.error && <p className="alert">{engine.status.error}</p>}
      {!reachable && <p className="meta">{t.pcOffFirst}</p>}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <div className="settings-actions">
        {running ? (
          <Button type="button" disabled={busy} onClick={() => void act(() => api(`${path}/stop`, { method: "POST" }))}>
            {e.stop}
          </Button>
        ) : (
          <Button
            type="button"
            variant="primary"
            disabled={busy || !reachable}
            onClick={() => void act(() => api(`${path}/start`, { method: "POST" }))}
          >
            {e.start}
          </Button>
        )}
        <Button type="button" onClick={onEdit}>
          {e.edit}
        </Button>
        <Button type="button" onClick={() => void toggleLogs()}>
          {logs ? e.hideOutput : e.showOutput}
        </Button>
      </div>
      {logs && (
        <div className="code-block"><pre className="mono" data-testid="engine-logs">
          {logs.length ? logs.join("\n") : e.noOutput}
        </pre></div>
      )}
      {!running && (
        <ConfirmAction
          label={e.remove}
          title={fill(e.removeTitle, { name: engine.name })}
          body={e.removeBody}
          onConfirm={() => void act(() => api(path, { method: "DELETE" }))}
        />
      )}
    </li>
  );
}

export function Engines() {
  const menuButton = useDrawerButton();
  const { t } = useI18n();
  const [engines, setEngines] = useState<Engine[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const editID = useRoute().params[1];
  const editing = editID === "new" ? "new" : engines?.find((item) => item.id === editID) ?? null;
  const setEditing = (item: Engine | "new" | null) => { location.hash = item ? `#/settings/models/${item === "new" ? "new" : encodeURIComponent(item.id)}` : "#/settings/models"; };

  const load = useCallback(async () => {
    try {
      setEngines(await api<Engine[]>("/engines"));
      setFailure(null);
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  }, [t]);

  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), POLL_MS);
    return () => clearInterval(timer);
  }, [editID, load]);

  if (editing) {
    return <EngineForm key={editID} engine={editing === "new" ? null : editing} onDone={() => setEditing(null)} />;
  }
  return (
    <>
      <ScreenHeader menuButton={menuButton} />
      <div className="page settings-page">
        <div className="settings-actions">
          <h1 className="headline">{t.engines.title}</h1>
          <Button type="button" onClick={() => setEditing("new")}>
            {t.engines.add}
          </Button>
        </div>
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {engines?.length === 0 && <p className="meta">{t.engines.empty}</p>}
        <ul className="list-group">
          {engines?.map((engine) => (
            <EngineRow key={engine.id} engine={engine} onChanged={() => void load()} onEdit={() => setEditing(engine)} />
          ))}
        </ul>
      </div></>
  );
}
