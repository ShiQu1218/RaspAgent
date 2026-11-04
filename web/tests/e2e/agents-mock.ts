import type { Page } from "@playwright/test";
import type { components } from "../../src/api/schema";

type Schemas = components["schemas"];
export type SessionEvent = { seq: number; kind: string; data: unknown };

export const claude: Schemas["Agent"] = {
  id: "a1",
  name: "Claude Code",
  host: "pc",
  start: "npx --yes @agentclientprotocol/claude-agent-acp@0.100.0",
  localModelEnv: { ANTHROPIC_BASE_URL: "{apiRoot}", ANTHROPIC_AUTH_TOKEN: "[set]", ANTHROPIC_MODEL: "{model}" },
};

export const hermes: Schemas["Agent"] = {
  id: "a2",
  name: "Hermes",
  host: "pi",
  start: "hermes acp",
  localModelEnv: { CUSTOM_BASE_URL: "{apiBase}", HERMES_MODEL: "{model}" },
};

export const localModel: Schemas["LocalModel"] = { engineId: "e1", engineName: "LM Studio", id: "qwen-3.8" };

export interface AgentMock {
  work: Schemas["WorkRecord"][];
  agents: Schemas["Agent"][];
  models: Schemas["LocalModel"][];
  sessions: Schemas["AgentSession"][];
  events: Record<string, SessionEvent[]>;
  created: Schemas["SessionInput"][];
  saved: Record<string, unknown>[];
  tested: Record<string, unknown>[];
  prompts: string[];
  promptBodies: Schemas["SessionPrompt"][];
  answers: { requestId: string; optionId: string }[];
  configs: { optionId: string; value: string }[];
  closed: string[];
  imported: unknown[];
  testResult: Schemas["AgentTestResult"];
  importResult: Schemas["ImportResult"];
  /** Popped per create attempt; an empty list means the create succeeds. */
  createFailures: { status: number; code: string; message: string }[];
  createDelayMs: number;
  /** Events every new session starts with. */
  initialEvents: { kind: string; data: unknown }[];
}

export function newAgentMock(overrides: Partial<AgentMock> = {}): AgentMock {
  return {
    work: [],
    agents: [claude],
    models: [localModel],
    sessions: [],
    events: {},
    created: [],
    saved: [],
    tested: [],
    prompts: [],
    promptBodies: [],
    answers: [],
    configs: [],
    closed: [],
    imported: [],
    testResult: { ok: true },
    importResult: { agents: 0, engines: 0, valuesToReenter: [] },
    createFailures: [],
    createDelayMs: 0,
    initialEvents: [],
    ...overrides,
  };
}

export function pushEvent(mock: AgentMock, sessionId: string, kind: string, data: unknown) {
  const events = mock.events[sessionId] ?? [];
  events.push({ seq: (events.at(-1)?.seq ?? 0) + 1, kind, data });
  mock.events[sessionId] = events;
}

export function openSession(mock: AgentMock, agent: Schemas["Agent"] = claude): string {
  const id = `s${mock.sessions.length + mock.closed.length + 1}`;
  mock.sessions.push({
    id,
    agentId: agent.id,
    agentName: agent.name,
    state: "ready",
    createdAt: "2026-11-03T09:00:00Z",
  });
  mock.events[id] = [];
  for (const event of mock.initialEvents) pushEvent(mock, id, event.kind, event.data);
  return id;
}

/** Answers the agent, model, session and settings routes the way the Hub does, from shared state. */
export async function routeAgents(page: Page, mock: AgentMock) {
  await page.route(/\/api\/v1\/(agents|models|sessions|settings|work)(\/|\?|$)/, async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname.replace("/api/v1", "");
    const method = request.method();
    const body = () => request.postDataJSON() as Record<string, unknown>;
    const parts = path.split("/").filter(Boolean);

    if (parts[0] === "work") {
      const live = mock.sessions.map((session): Schemas["WorkRecord"] => ({ ...session, kind: "assistant", state: session.state === "loading-model" ? "starting" : session.state, title: ((mock.events[session.id] ?? []).find((event) => event.kind === "prompt")?.data as { text?: string })?.text?.split("\n")[0] ?? session.agentName, modelId: session.modelId ?? "", updatedAt: session.createdAt, endedAt: null }));
      const records = [...live, ...mock.work.filter((work) => !live.some((item) => item.id === work.id))];
      if (parts.length === 1) {
        const offset = Number(url.searchParams.get("before") ?? 0);
        const limit = Number(url.searchParams.get("limit") ?? 30);
        return route.fulfill({ json: { items: records.slice(offset, offset + limit), nextBefore: records.length > offset + limit ? String(offset + limit) : null } });
      }
      if (method === "POST" && parts[2] === "end") {
        const task = records.find((item) => item.id === parts[1]);
        if (!task) return route.fulfill({ status: 404 });
        mock.work = [...mock.work.filter((item) => item.id !== task.id), { ...task, state: "ended", endedAt: new Date().toISOString() }];
        mock.sessions = mock.sessions.filter((item) => item.id !== task.id);
        return route.fulfill({ status: 204 });
      }
      if (parts[2] === "events") {
        const after = Number(url.searchParams.get("after") ?? 0);
        const limit = Number(url.searchParams.get("limit") ?? 200);
        const events = (mock.events[parts[1]] ?? []).filter((event) => event.seq > after);
        return route.fulfill({ json: { items: events.slice(0, limit), nextAfter: events.length > limit ? events[limit - 1].seq : null } });
      }
      if (method === "DELETE") { mock.work = mock.work.filter((work) => work.id !== parts[1]); return route.fulfill({ status: 204 }); }
    }
    if (path === "/models") return route.fulfill({ json: mock.models });
    if (path === "/agents/templates") {
      return route.fulfill({ json: [
        { name: "Claude Code", host: "pc", start: claude.start },
        { name: "Claude Code + local model", host: "pc", start: claude.start, localModelEnv: claude.localModelEnv },
        { name: "Hermes", host: "pi", start: "hermes acp" },
      ] });
    }
    if (path === "/agents/test") {
      mock.tested.push(body());
      return route.fulfill({ json: mock.testResult });
    }
    if (path === "/agents") {
      if (method === "GET") return route.fulfill({ json: mock.agents });
      const input = body();
      mock.saved.push(input);
      const { confirmed: _confirmed, ...definition } = input;
      const agent = { ...definition, id: `a${mock.agents.length + 10}` } as Schemas["Agent"];
      mock.agents.push(agent);
      return route.fulfill({ status: 201, json: agent });
    }
    if (parts[0] === "agents" && parts[2] === "duplicate") {
      const source = mock.agents.find((agent) => agent.id === parts[1])!;
      const copy = { ...source, id: `a${mock.agents.length + 10}`, name: `${source.name} copy` };
      mock.agents.push(copy);
      return route.fulfill({ status: 201, json: copy });
    }
    if (parts[0] === "agents") {
      if (method === "DELETE") {
        mock.agents = mock.agents.filter((agent) => agent.id !== parts[1]);
        return route.fulfill({ status: 204 });
      }
      const input = body();
      mock.saved.push(input);
      const { confirmed: _confirmed, ...definition } = input;
      const agent = { ...definition, id: parts[1] } as Schemas["Agent"];
      mock.agents = mock.agents.map((current) => (current.id === parts[1] ? agent : current));
      return route.fulfill({ json: agent });
    }
    if (path === "/settings/export") {
      return route.fulfill({ json: { agents: mock.agents.map(({ id: _id, ...rest }) => rest), engines: [] } });
    }
    if (path === "/settings/import") {
      const bundle = body() as { agents: Schemas["Agent"][] };
      mock.imported.push(bundle);
      mock.agents.push(...bundle.agents.map((agent, index) => ({ ...agent, id: `i${index}` })));
      return route.fulfill({ json: mock.importResult });
    }
    if (path === "/sessions") {
      if (method === "GET") return route.fulfill({ json: mock.sessions });
      const input = body() as unknown as Schemas["SessionInput"];
      mock.created.push(input);
      if (mock.createDelayMs) await new Promise((resolve) => setTimeout(resolve, mock.createDelayMs));
      const failure = mock.createFailures.shift();
      if (failure) {
        return route.fulfill({
          status: failure.status,
          json: { error: { code: failure.code, message: failure.message } },
        });
      }
      const agent = mock.agents.find((candidate) => candidate.id === input.agentId)!;
      const id = openSession(mock, agent);
      const session = mock.sessions.find((candidate) => candidate.id === id)!;
      if (input.localModel) session.modelId = input.localModel.id;
      return route.fulfill({ status: 201, json: session });
    }

    const id = parts[1];
    const session = mock.sessions.find((candidate) => candidate.id === id);
    if (!session) {
      return route.fulfill({ status: 404, json: { error: { code: "session_not_found", message: "gone" } } });
    }
    switch (parts[2]) {
      case undefined:
        mock.work.push({ ...session, kind: "assistant", modelId: session.modelId ?? "", title: session.agentName, state: "ended", updatedAt: session.createdAt, endedAt: session.createdAt });
        pushEvent(mock, id, "exited", {});
        mock.closed.push(id);
        mock.sessions = mock.sessions.filter((candidate) => candidate.id !== id);
        return route.fulfill({ status: 204 });
      case "events": {
        const after = Number(url.searchParams.get("after") ?? 0);
        const lines = (mock.events[id] ?? [])
          .filter((event) => event.seq > after)
          .map((event) => `id: ${event.seq}\nevent: ${event.kind}\ndata: ${JSON.stringify(event)}\n\n`);
        return route.fulfill({ contentType: "text/event-stream", body: lines.join("") });
      }
      case "prompt":
        mock.prompts.push(body().text as string);
        mock.promptBodies.push(body() as unknown as Schemas["SessionPrompt"]);
        pushEvent(mock, id, "prompt", { text: body().text, attachments: ((body().attachments ?? []) as { name: string }[]).map((item) => item.name) });
        session.state = "working";
        return route.fulfill({ status: 202, body: "" });
      case "cancel":
        return route.fulfill({ status: 202, body: "" });
      case "config":
        mock.configs.push(body() as { optionId: string; value: string });
        return route.fulfill({ status: 204 });
      case "permissions": {
        if (mock.answers.some((answer) => answer.requestId === parts[3])) {
          return route.fulfill({ status: 409, json: { error: { code: "already_answered", message: "answered" } } });
        }
        const optionId = body().optionId as string;
        mock.answers.push({ requestId: parts[3], optionId });
        pushEvent(mock, id, "permission_resolved", { id: parts[3], outcome: { outcome: "selected", optionId } });
        return route.fulfill({ status: 204 });
      }
    }
    return route.fulfill({ status: 404, json: { error: { code: "not_found", message: path } } });
  });
}
