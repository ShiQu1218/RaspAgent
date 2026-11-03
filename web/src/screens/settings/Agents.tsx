import { SettingsHeader } from "./SettingsHeader";
import { useRoute } from "../../app/routes";
import { Button, IconButton } from "../../ui/primitives";
import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { AgentForm } from "./AgentForm";

type Schemas = components["schemas"];
type Agent = Schemas["Agent"];

export function Agents() {
  const { t } = useI18n();
  const a = t.agents;
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const editID = useRoute().params[1];
  const editing = editID === "new" ? "new" : agents?.find((item) => item.id === editID) ?? null;
  const setEditing = (item: Agent | "new" | null) => { location.hash = item ? `#/settings/assistants/${item === "new" ? "new" : encodeURIComponent(item.id)}` : "#/settings/assistants"; };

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
    void act(load);
  }, [editID, act, load]);

  const duplicate = (agent: Agent) =>
    act(async () => {
      const copy = await api<Agent>(`/agents/${encodeURIComponent(agent.id)}/duplicate`, { method: "POST" });
      await load();
      setEditing(copy);
    });

  const remove = (agent: Agent) =>
    act(async () => {
      await api(`/agents/${encodeURIComponent(agent.id)}`, { method: "DELETE" });
      await load();
    });

  if (editing) {
    return <AgentForm key={editID} agent={editing === "new" ? null : editing} onDone={() => setEditing(null)} />;
  }
  return (
    <>
      <SettingsHeader title={a.title} actions={<IconButton icon="plus" label={a.add} onClick={() => setEditing("new")} />} />
      <div className="page settings-page">
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {agents?.length === 0 && <p className="meta">{a.empty}</p>}
        <ul className="list-group">
          {agents?.map((agent) => (
            <li className="list-row settings-stack" key={agent.id} data-testid="agent-row">
              <div>
                <span>{agent.name}</span>
                <p className="meta">{agent.host === "pc" ? t.pc : t.pi}</p>
              </div>
              <code className="mono meta">{agent.start}</code>
              <div className="settings-actions">
                <Button type="button" onClick={() => setEditing(agent)}>
                  {a.edit}
                </Button>
                <Button type="button" onClick={() => void duplicate(agent)}>
                  {a.duplicate}
                </Button>
              </div>
              <ConfirmAction
                label={t.engines.remove}
                title={fill(t.engines.removeTitle, { name: agent.name })}
                body={a.removeBody}
                onConfirm={() => void remove(agent)}
              />
            </li>
          ))}
        </ul>
      </div></>
  );
}
