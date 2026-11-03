import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction } from "../app/ConfirmAction";
import { usePcReady } from "../app/LiveStatus";
import { fill, useI18n } from "../i18n";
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
    <li className="row engine" data-testid="engine-row">
      <div className="row-head">
        <div>
          <strong>{engine.name}</strong>
          <p className="muted">
            {engine.host === "pc" ? e.form.hostPc : e.form.hostPi} ·{" "}
            {engine.type === "cli" ? e.form.typeCli : e.form.typeApi}
          </p>
        </div>
        {engine.type !== "cli" && <span className={`pill pill-${state}`}>{e.state[state]}</span>}
      </div>
      {engine.type === "cli" && <p className="muted">{e.cliNote}</p>}
      {engine.status.error && <p className="error-text">{engine.status.error}</p>}
      {!reachable && <p className="muted">{t.pcOffFirst}</p>}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <div className="row-actions">
        {engine.type !== "cli" &&
          (running ? (
            <button type="button" className="button" disabled={busy} onClick={() => void act(() => api(`${path}/stop`, { method: "POST" }))}>
              {e.stop}
            </button>
          ) : (
            <button
              type="button"
              className="button primary"
              disabled={busy || !reachable}
              onClick={() => void act(() => api(`${path}/start`, { method: "POST" }))}
            >
              {e.start}
            </button>
          ))}
        <button type="button" className="button" onClick={onEdit}>
          {e.edit}
        </button>
        {engine.type !== "cli" && (
          <button type="button" className="button" onClick={() => void toggleLogs()}>
            {logs ? e.hideOutput : e.showOutput}
          </button>
        )}
      </div>
      {logs && (
        <pre className="logs" data-testid="engine-logs">
          {logs.length ? logs.join("\n") : e.noOutput}
        </pre>
      )}
      {!running && (
        <ConfirmAction
          label={e.remove}
          title={fill(e.removeTitle, { name: engine.name })}
          body={e.removeBody}
          className="text-action"
          onConfirm={() => void act(() => api(path, { method: "DELETE" }))}
        />
      )}
    </li>
  );
}

export function Engines() {
  const { t } = useI18n();
  const [engines, setEngines] = useState<Engine[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [editing, setEditing] = useState<Engine | "new" | null>(null);

  const load = useCallback(async () => {
    try {
      setEngines(await api<Engine[]>("/engines"));
      setFailure(null);
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  }, [t]);

  useEffect(() => {
    if (editing) return;
    void load();
    const timer = setInterval(() => void load(), POLL_MS);
    return () => clearInterval(timer);
  }, [editing, load]);

  if (editing) {
    return <EngineForm engine={editing === "new" ? null : editing} onDone={() => setEditing(null)} />;
  }
  return (
    <main className="screen">
      <div className="screen-head">
        <h1 className="screen-title">{t.engines.title}</h1>
        <button type="button" className="button compact" onClick={() => setEditing("new")}>
          {t.engines.add}
        </button>
      </div>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {engines?.length === 0 && <p className="empty">{t.engines.empty}</p>}
      <ul className="rows">
        {engines?.map((engine) => (
          <EngineRow key={engine.id} engine={engine} onChanged={() => void load()} onEdit={() => setEditing(engine)} />
        ))}
      </ul>
    </main>
  );
}
