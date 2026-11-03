import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";

type Schemas = components["schemas"];

interface Props {
  agents: Schemas["Agent"][];
  engines: Schemas["Engine"][];
  sessions: Schemas["AgentSession"][];
  onAgent: (agent: Schemas["Agent"]) => void;
  onEngine: (engine: Schemas["Engine"]) => void;
  onSession: (session: Schemas["AgentSession"]) => void;
}

export function AgentPicker({ agents, engines, sessions, onAgent, onEngine, onSession }: Props) {
  const { t } = useI18n();
  const c = t.chat;
  const ready = engines.filter((engine) => engine.status.state === "ready");
  const hostName = (host: string) => (host === "pc" ? t.pc : t.pi);

  if (agents.length === 0 && ready.length === 0 && sessions.length === 0) {
    return (
      <>
        <p className="empty">{c.noEngine}</p>
        <a className="button link-button" href="#/engines">
          {c.goEngines}
        </a>
        <a className="button link-button" href="#/agents">
          {c.goAgents}
        </a>
      </>
    );
  }
  return (
    <>
      {sessions.length > 0 && (
        <section className="choices">
          <h2 className="choices-title">{c.openSessions}</h2>
          {sessions.map((session) => (
            <button key={session.id} type="button" className="choice" data-testid="session-choice" onClick={() => onSession(session)}>
              <strong>{session.agentName}</strong>
              {session.modelId && <span className="muted">{session.modelId}</span>}
            </button>
          ))}
        </section>
      )}
      {agents.length > 0 && (
        <section className="choices">
          <h2 className="choices-title">{c.pickAgent}</h2>
          {agents.map((agent) => (
            <button key={agent.id} type="button" className="choice" data-testid="agent-choice" onClick={() => onAgent(agent)}>
              <strong>{agent.name}</strong>
              <span className="muted">{hostName(agent.host)}</span>
            </button>
          ))}
        </section>
      )}
      {ready.length > 0 && (
        <section className="choices">
          <h2 className="choices-title">{c.direct}</h2>
          {ready.map((engine) => (
            <button key={engine.id} type="button" className="choice" data-testid="engine-choice" onClick={() => onEngine(engine)}>
              <strong>{engine.name}</strong>
              <span className="muted">{hostName(engine.host)}</span>
            </button>
          ))}
        </section>
      )}
    </>
  );
}
