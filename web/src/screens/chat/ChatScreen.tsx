import { useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";
import { AgentPicker } from "./AgentPicker";
import { EngineChat } from "./EngineChat";
import { ModelPicker } from "./ModelPicker";
import { SessionView } from "./SessionView";
import { forgetPrompts } from "./useSession";

type Schemas = components["schemas"];

const SESSION_KEY = "chat:session";
const ENGINE_KEY = "chat:engine";

interface Loaded {
  agents: Schemas["Agent"][];
  engines: Schemas["Engine"][];
  models: Schemas["LocalModel"][];
  sessions: Schemas["AgentSession"][];
}

async function loadAll(): Promise<Loaded> {
  const [agents, engines, models, sessions] = await Promise.all([
    api<Schemas["Agent"][]>("/agents"),
    api<Schemas["Engine"][]>("/engines"),
    // A missing model list leaves the typed model ID and the agent's own model usable.
    api<Schemas["LocalModel"][]>("/models").catch((): Schemas["LocalModel"][] => []),
    api<Schemas["AgentSession"][]>("/sessions"),
  ]);
  return { agents, engines, models, sessions };
}

export function ChatScreen() {
  const { t } = useI18n();
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [agent, setAgent] = useState<Schemas["Agent"] | null>(null);
  const [engine, setEngine] = useState<Schemas["Engine"] | null>(null);
  const [session, setSession] = useState<Schemas["AgentSession"] | null>(null);

  useEffect(() => {
    let current = true;
    loadAll().then(
      (next) => {
        if (!current) return;
        setLoaded(next);
        // Returning to the same work after a reload; other open sessions wait in the list.
        const storedSession = next.sessions.find((candidate) => candidate.id === localStorage.getItem(SESSION_KEY));
        const storedEngine = next.engines.find(
          (candidate) => candidate.id === localStorage.getItem(ENGINE_KEY) && candidate.status.state === "ready",
        );
        if (storedSession) setSession(storedSession);
        else if (storedEngine) setEngine(storedEngine);
      },
      (error) => {
        if (current) setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
      },
    );
    return () => {
      current = false;
    };
  }, [t]);

  const openSession = (next: Schemas["AgentSession"]) => {
    localStorage.setItem(SESSION_KEY, next.id);
    setAgent(null);
    setSession(next);
  };

  const backToPicker = () => {
    setSession(null);
    setEngine(null);
    setAgent(null);
    loadAll().then(setLoaded, () => setFailure(t.error.unreachable));
  };

  const newSession = async () => {
    if (!session) return;
    localStorage.removeItem(SESSION_KEY);
    forgetPrompts(session.id);
    // A session that already ended may be gone, and starting over is still right.
    await api(`/sessions/${encodeURIComponent(session.id)}`, { method: "DELETE" }).catch(() => undefined);
    backToPicker();
  };

  const body = () => {
    if (session) return <SessionView key={session.id} session={session} onNew={() => void newSession()} />;
    if (!loaded) return null;
    if (engine) {
      return (
        <EngineChat
          key={engine.id}
          engine={engine}
          models={loaded.models}
          onBack={() => {
            localStorage.removeItem(ENGINE_KEY);
            backToPicker();
          }}
        />
      );
    }
    if (agent) {
      return (
        <ModelPicker agent={agent} models={loaded.models} engines={loaded.engines} onOpen={openSession} onBack={() => setAgent(null)} />
      );
    }
    return (
      <AgentPicker
        agents={loaded.agents}
        engines={loaded.engines}
        sessions={loaded.sessions}
        onAgent={setAgent}
        onEngine={(next) => {
          localStorage.setItem(ENGINE_KEY, next.id);
          setEngine(next);
        }}
        onSession={openSession}
      />
    );
  };

  return (
    <main className="screen chat">
      {!session && !engine && <h1 className="screen-title">{t.chat.title}</h1>}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {body()}
    </main>
  );
}
