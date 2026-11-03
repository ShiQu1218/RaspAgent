import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../app/ConfirmAction";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";

type Schemas = components["schemas"];
type Choice = { engineId: string; id: string } | null;

interface Props {
  agent: Schemas["Agent"];
  models: Schemas["LocalModel"][];
  engines: Schemas["Engine"][];
  onOpen: (session: Schemas["AgentSession"]) => void;
  onBack: () => void;
}

export function ModelPicker({ agent, models, engines, onOpen, onBack }: Props) {
  const { t } = useI18n();
  const c = t.chat;
  const pcReady = usePcReady();
  const [busy, setBusy] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [logs, setLogs] = useState<string[] | null>(null);
  // undefined means no choice is waiting for the PC; null is the agent's own model.
  const [needsPc, setNeedsPc] = useState<Choice | undefined>(undefined);
  const [waking, setWaking] = useState(false);
  const [conflict, setConflict] = useState<{ choice: Choice; holder: Schemas["AgentSession"] } | null>(null);
  const [typed, setTyped] = useState("");
  const [engineId, setEngineId] = useState(engines[0]?.id ?? "");

  const showFailure = async (choice: Choice, error: unknown) => {
    setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    if (!choice) return;
    const path = `/engines/${encodeURIComponent(choice.engineId)}/logs`;
    setLogs(await api<string[]>(path).catch(() => null));
  };

  const open = async (choice: Choice) => {
    setBusy(choice ? fill(c.loadingModel, { model: choice.id }) : fill(c.startingAgent, { agent: agent.name }));
    setFailure(null);
    setLogs(null);
    setNeedsPc(undefined);
    try {
      const body = { agentId: agent.id, ...(choice ? { localModel: choice } : {}) };
      onOpen(await api<Schemas["AgentSession"]>("/sessions", { method: "POST", body }));
    } catch (error) {
      if (error instanceof ApiError && error.code === "pc_offline") {
        setNeedsPc(choice);
      } else if (error instanceof ApiError && error.code === "session_conflict") {
        const sessions = await api<Schemas["AgentSession"][]>("/sessions").catch((): Schemas["AgentSession"][] => []);
        const holder = sessions.find((session) => session.modelId) ?? sessions[0];
        if (holder) setConflict({ choice, holder });
        else await showFailure(choice, error);
      } else {
        await showFailure(choice, error);
      }
    } finally {
      setBusy(null);
    }
  };

  // The PC answering is the signal to carry on with what the person already chose.
  const retry = useRef(open);
  retry.current = open;
  useEffect(() => {
    if (!waking || !pcReady) return;
    setWaking(false);
    void retry.current(needsPc ?? null);
  }, [waking, pcReady, needsPc]);

  const wake = async () => {
    setFailure(null);
    try {
      await api("/power/wake", { method: "POST" });
      setWaking(true);
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };

  const closeHolderAndLoad = async () => {
    if (!conflict) return;
    const { choice, holder } = conflict;
    setConflict(null);
    try {
      await api(`/sessions/${encodeURIComponent(holder.id)}`, { method: "DELETE" });
      await open(choice);
    } catch (error) {
      await showFailure(choice, error);
    }
  };

  const submitTyped = (event: FormEvent) => {
    event.preventDefault();
    if (typed.trim() && engineId) void open({ engineId, id: typed.trim() });
  };

  if (waking || busy) {
    return (
      <p role="status" className="empty">
        {waking ? c.wakingPc : busy}
      </p>
    );
  }
  return (
    <>
      <div className="screen-head">
        <h2 className="choices-title">{fill(c.pickModel, { agent: agent.name })}</h2>
        <button type="button" className="text-button" onClick={onBack}>
          {c.back}
        </button>
      </div>
      {needsPc !== undefined && (
        <div role="alert" className="alert alert-action">
          <span>{c.pcNeeded}</span>
          <button type="button" className="text-action" onClick={() => void wake()}>
            {t.action.wake}
          </button>
        </div>
      )}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {logs && (
        <>
          <pre className="logs" data-testid="engine-logs">
            {logs.length ? logs.join("\n") : t.engines.noOutput}
          </pre>
          <p className="muted">{c.contextHint}</p>
        </>
      )}
      <section className="choices">
        <button type="button" className="choice" onClick={() => void open(null)}>
          <strong>{c.ownModel}</strong>
        </button>
        {models.map((model) => (
          <button
            key={`${model.engineId}/${model.id}`}
            type="button"
            className="choice"
            data-testid="model-choice"
            onClick={() => void open({ engineId: model.engineId, id: model.id })}
          >
            <strong>{model.id}</strong>
            <span className="muted">{model.engineName}</span>
          </button>
        ))}
      </section>
      {engines.length > 0 && (
        <form className="form" onSubmit={submitTyped}>
          <label>
            {c.typedModel}
            <input spellCheck={false} autoCapitalize="off" value={typed} onChange={(e) => setTyped(e.target.value)} />
          </label>
          {engines.length > 1 && (
            <label>
              {c.engine}
              <select value={engineId} onChange={(e) => setEngineId(e.target.value)}>
                {engines.map((engine) => (
                  <option key={engine.id} value={engine.id}>
                    {engine.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          <button type="submit" className="button" disabled={!typed.trim()}>
            {c.useTyped}
          </button>
        </form>
      )}
      {conflict && (
        <ConfirmDialog
          title={c.conflictTitle}
          confirmLabel={c.conflictConfirm}
          danger
          onCancel={() => setConflict(null)}
          onConfirm={() => void closeHolderAndLoad()}
        >
          <p>{fill(c.conflictBody, { agent: conflict.holder.agentName, model: conflict.holder.modelId ?? "" })}</p>
        </ConfirmDialog>
      )}
    </>
  );
}
