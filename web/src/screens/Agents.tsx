import { useCallback, useEffect, useState, type ChangeEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction, ConfirmDialog } from "../app/ConfirmAction";
import { SetupTabs } from "../app/SetupTabs";
import { fill, useI18n } from "../i18n";
import { AgentForm } from "./AgentForm";

type Schemas = components["schemas"];
type Agent = Schemas["Agent"];

function parseBundle(text: string): Record<string, unknown> | null {
  try {
    const value = JSON.parse(text) as unknown;
    if (typeof value !== "object" || value === null) return null;
    const bundle = value as Record<string, unknown>;
    return Array.isArray(bundle.agents) || Array.isArray(bundle.engines) ? bundle : null;
  } catch {
    return null;
  }
}

function saveFile(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  URL.revokeObjectURL(url);
}

export function Agents() {
  const { t } = useI18n();
  const a = t.agents;
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [editing, setEditing] = useState<Agent | "new" | null>(null);
  const [exporting, setExporting] = useState(false);
  const [imported, setImported] = useState<Schemas["ImportResult"] | null>(null);

  const load = useCallback(async () => {
    setAgents(await api<Agent[]>("/agents"));
  }, []);

  const act = useCallback(
    async (work: () => Promise<void>) => {
      setFailure(null);
      try {
        await work();
      } catch (error) {
        setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
      }
    },
    [t],
  );

  useEffect(() => {
    if (!editing) void act(load);
  }, [editing, act, load]);

  const duplicate = (agent: Agent) =>
    act(async () => {
      setEditing(await api<Agent>(`/agents/${encodeURIComponent(agent.id)}/duplicate`, { method: "POST" }));
    });

  const remove = (agent: Agent) =>
    act(async () => {
      await api(`/agents/${encodeURIComponent(agent.id)}`, { method: "DELETE" });
      await load();
    });

  const download = () =>
    act(async () => {
      setExporting(false);
      const response = await fetch("/api/v1/settings/export");
      if (!response.ok) throw new ApiError(`http_${response.status}`, fill(t.error.failed, { code: String(response.status) }));
      saveFile(await response.blob(), "raspberry-agent-setup.json");
    });

  const importFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setImported(null);
    void act(async () => {
      const bundle = parseBundle(await file.text());
      if (!bundle) {
        setFailure(a.importInvalid);
        return;
      }
      setImported(await api<Schemas["ImportResult"]>("/settings/import", { method: "POST", body: bundle }));
      await load();
    });
  };

  if (editing) {
    return <AgentForm agent={editing === "new" ? null : editing} onDone={() => setEditing(null)} />;
  }
  return (
    <main className="screen">
      <SetupTabs current="agents" />
      <div className="screen-head">
        <h1 className="screen-title">{a.title}</h1>
        <button type="button" className="button compact" onClick={() => setEditing("new")}>
          {a.add}
        </button>
      </div>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {agents?.length === 0 && <p className="empty">{a.empty}</p>}
      <ul className="rows">
        {agents?.map((agent) => (
          <li className="row" key={agent.id} data-testid="agent-row">
            <div>
              <strong>{agent.name}</strong>
              <p className="muted">{agent.host === "pc" ? t.pc : t.pi}</p>
            </div>
            <code className="row-command">{agent.start}</code>
            <div className="row-actions">
              <button type="button" className="button" onClick={() => setEditing(agent)}>
                {a.edit}
              </button>
              <button type="button" className="button" onClick={() => void duplicate(agent)}>
                {a.duplicate}
              </button>
            </div>
            <ConfirmAction
              label={t.engines.remove}
              title={fill(t.engines.removeTitle, { name: agent.name })}
              body={a.removeBody}
              className="text-action"
              onConfirm={() => void remove(agent)}
            />
          </li>
        ))}
      </ul>
      <section className="setup-transfer">
        <h2 className="choices-title">{a.shareTitle}</h2>
        <p className="muted">{a.shareBody}</p>
        <div className="row-actions">
          <button type="button" className="button" onClick={() => setExporting(true)}>
            {a.export}
          </button>
          <label className="button upload">
            {a.import}
            <input type="file" className="sr-only" accept="application/json,.json" onChange={importFile} />
          </label>
        </div>
        {imported && (
          <div className="note" data-testid="import-result">
            <p>{fill(a.importDone, { agents: String(imported.agents), engines: String(imported.engines) })}</p>
            {imported.valuesToReenter.length > 0 && (
              <>
                <p>{a.reenter}</p>
                <ul>
                  {imported.valuesToReenter.map((value) => (
                    <li key={value}>{value}</li>
                  ))}
                </ul>
              </>
            )}
          </div>
        )}
      </section>
      {exporting && (
        <ConfirmDialog title={a.exportTitle} confirmLabel={a.export} onCancel={() => setExporting(false)} onConfirm={() => void download()}>
          <p>{a.exportBody}</p>
        </ConfirmDialog>
      )}
    </main>
  );
}
