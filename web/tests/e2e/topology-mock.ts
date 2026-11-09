import type { Page } from "@playwright/test";
import type { components } from "../../src/api/schema";
import { claude, hermes } from "./agents-mock";

type Schemas = components["schemas"];

export const reviewed: Schemas["GrantPolicy"] = { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" };

export const studio: Schemas["TopologyComputer"] = { id: 1, mac: "aa:bb:cc:dd:ee:01", agentUrl: "https://studio:8443", state: "online-ready" };
export const laptop: Schemas["TopologyComputer"] = { id: 2, mac: "aa:bb:cc:dd:ee:02", agentUrl: "https://laptop:8443", state: "offline" };

export const lmStudio: Schemas["Engine"] = {
  id: "e1",
  name: "LM Studio",
  host: "pc",
  computerId: 1,
  type: "openai-api",
  start: "lms server start",
  apiBase: "http://127.0.0.1:1234/v1",
  status: { state: "stopped" },
};

export function sampleTopology(): Schemas["Topology"] {
  return {
    computers: [studio, laptop],
    assistants: [
      { ...hermes, computerId: 2, engineId: "e2" },
      { ...claude, computerId: 1, engineId: "e1" },
    ],
    models: [
      { id: "e1", name: "LM Studio", host: "pc", computerId: 1 },
      { id: "e2", name: "Ollama", host: "pc", computerId: 2 },
    ],
    grants: [
      { agentId: "a2", computerId: 1, policy: reviewed },
      { agentId: "a2", computerId: 2, policy: reviewed },
      { agentId: "a1", computerId: 1, policy: { ...reviewed, "high-risk": "allow" } },
    ],
    layout: {},
    finding: { kind: "high-risk-without-approval", agentId: "a1", computerId: 1 },
  };
}

const HOUR_MS = 3600_000;

/** One online peer with an assistant, and one that is off with no cached topology. */
export function samplePeers(): Schemas["Peer"][] {
  return [
    {
      name: "desk",
      dnsName: "desk.tail1.ts.net",
      url: "https://desk.tail1.ts.net:8443",
      os: "windows",
      state: "online",
      fetchedAt: new Date().toISOString(),
      topology: {
        computers: [{ id: 1, mac: "aa:bb:cc:dd:ee:10", agentUrl: "https://desk.tail1.ts.net:8443", state: "online-ready" }],
        assistants: [{ id: "c1", name: "Codex", host: "pc", computerId: 1, start: "codex acp", engineId: "d1", localModelEnv: {} }],
        models: [{ id: "d1", name: "Ollama", host: "pc", computerId: 1 }],
        grants: [{ agentId: "c1", computerId: 1, policy: reviewed }],
        layout: {},
        finding: null,
      },
    },
    { name: "nas", dnsName: "nas.tail1.ts.net", url: "https://nas.tail1.ts.net:8443", os: "linux", state: "offline", fetchedAt: new Date(Date.now() - 2 * HOUR_MS).toISOString() },
  ];
}

interface Sent {
  path: string;
  /** The `computer` query parameter, or null for the unscoped URL. */
  computer: string | null;
  body: Record<string, unknown>;
}

export interface TopologyMock {
  topology: Schemas["Topology"];
  fetches: number;
  grantPuts: { path: string; body: { policy: Schemas["GrantPolicy"] } }[];
  grantDeletes: string[];
  agentPuts: Sent[];
  enginePuts: Sent[];
  layoutPuts: { positions: Record<string, { x: number; y: number }> }[];
  /** Answers the next agent PUT with this error instead of saving it. */
  agentFailure: { status: number; code: string; message: string } | null;
  /** The /peers answer, or an HTTP status to fail it with; remote grant edits change it. */
  peers: Schemas["Peer"][] | number;
  peerFetches: number;
  remotePuts: { path: string; body: { policy: Schemas["GrantPolicy"] } }[];
  remoteDeletes: string[];
  /** Answers the next remote grant PUT with this error instead of saving it. */
  remoteFailure: { status: number; code: string; message: string } | null;
  wakes: string[];
  /** Answers the next wake POST with this error instead of 202. */
  wakeFailure: { status: number; code: string; message: string } | null;
}

/** `peers` is the /peers answer, or an HTTP status to fail it with. */
export async function mockTopology(page: Page, topology = sampleTopology(), peers: Schemas["Peer"][] | number = samplePeers()): Promise<TopologyMock> {
  const mock: TopologyMock = {
    topology,
    fetches: 0,
    grantPuts: [],
    grantDeletes: [],
    agentPuts: [],
    enginePuts: [],
    layoutPuts: [],
    agentFailure: null,
    peers,
    peerFetches: 0,
    remotePuts: [],
    remoteDeletes: [],
    remoteFailure: null,
    wakes: [],
    wakeFailure: null,
  };
  const sent = (url: string, body: unknown): Sent => {
    const parsed = new URL(url);
    return { path: parsed.pathname, computer: parsed.searchParams.get("computer"), body: body as Record<string, unknown> };
  };
  await page.route("**/api/v1/topology", (route) => {
    mock.fetches++;
    return route.fulfill({ json: mock.topology });
  });
  await page.route("**/api/v1/peers", (route) => {
    mock.peerFetches++;
    const answer = mock.peers;
    return typeof answer === "number" ? route.fulfill({ status: answer, json: { error: { code: "internal", message: "boom" } } }) : route.fulfill({ json: answer });
  });
  await page.route("**/api/v1/peers/*/remote-grants/*", (route) => {
    const path = new URL(route.request().url()).pathname;
    const [dnsName, , agentId] = path.split("/").slice(-3).map(decodeURIComponent);
    const list = typeof mock.peers === "number" ? [] : mock.peers;
    const update = (change: (grants: Schemas["RemoteGrant"][]) => Schemas["RemoteGrant"][]) => {
      mock.peers = list.map((p) => (p.dnsName === dnsName ? { ...p, remoteGrants: change((p.remoteGrants ?? []).filter((g) => g.agentId !== agentId)) } : p));
    };
    if (route.request().method() === "DELETE") {
      mock.remoteDeletes.push(path);
      update((others) => others);
      return route.fulfill({ status: 204 });
    }
    const body = route.request().postDataJSON() as { policy: Schemas["GrantPolicy"] };
    mock.remotePuts.push({ path, body });
    if (mock.remoteFailure) {
      const { status, code, message } = mock.remoteFailure;
      mock.remoteFailure = null;
      return route.fulfill({ status, json: { error: { code, message } } });
    }
    const grant = { peer: "studio.tail1.ts.net", agentId, policy: body.policy };
    update((others) => [...others, grant]);
    return route.fulfill({ json: grant });
  });
  await page.route("**/api/v1/peers/*/wake", (route) => {
    mock.wakes.push(new URL(route.request().url()).pathname);
    if (mock.wakeFailure) {
      const { status, code, message } = mock.wakeFailure;
      mock.wakeFailure = null;
      return route.fulfill({ status, json: { error: { code, message } } });
    }
    return route.fulfill({ status: 202 });
  });
  await page.route("**/api/v1/topology/layout", (route) => {
    mock.layoutPuts.push(route.request().postDataJSON());
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/v1/grants/*/*", (route) => {
    const path = new URL(route.request().url()).pathname;
    const [agentId, computerId] = path.split("/").slice(-2);
    const others = mock.topology.grants.filter((g) => !(g.agentId === agentId && g.computerId === Number(computerId)));
    if (route.request().method() === "DELETE") {
      mock.grantDeletes.push(path);
      mock.topology = { ...mock.topology, grants: others };
      return route.fulfill({ status: 204 });
    }
    const body = route.request().postDataJSON() as { policy: Schemas["GrantPolicy"] };
    mock.grantPuts.push({ path, body });
    const grant = { agentId, computerId: Number(computerId), policy: body.policy };
    const at = mock.topology.grants.findIndex((g) => g.agentId === agentId && g.computerId === grant.computerId);
    const grants = at < 0 ? [...others, grant] : mock.topology.grants.map((g, i) => (i === at ? grant : g));
    mock.topology = { ...mock.topology, grants };
    return route.fulfill({ json: grant });
  });
  await page.route(/\/api\/v1\/agents\/[^/?]+(\?.*)?$/, (route) => {
    if (route.request().method() !== "PUT") return route.fallback();
    const request = sent(route.request().url(), route.request().postDataJSON());
    mock.agentPuts.push(request);
    if (mock.agentFailure) {
      const { status, code, message } = mock.agentFailure;
      mock.agentFailure = null;
      return route.fulfill({ status, json: { error: { code, message } } });
    }
    const id = request.path.split("/").pop()!;
    const { confirmed: _, ...definition } = request.body;
    const saved = { ...(definition as Schemas["AgentDefinition"]), id };
    mock.topology = { ...mock.topology, assistants: mock.topology.assistants.map((a) => (a.id === id ? saved : a)) };
    return route.fulfill({ json: saved });
  });
  await page.route(/\/api\/v1\/engines(\/[^/?]+)?(\?.*)?$/, (route) => {
    if (route.request().method() === "GET") return route.fulfill({ json: [lmStudio] });
    if (route.request().method() !== "PUT") return route.fallback();
    const request = sent(route.request().url(), route.request().postDataJSON());
    mock.enginePuts.push(request);
    const id = request.path.split("/").pop()!;
    const body = request.body as { name: string; host: "pc"; computerId?: number };
    mock.topology = {
      ...mock.topology,
      models: mock.topology.models.map((m) => (m.id === id ? { id, name: body.name, host: body.host, computerId: body.computerId } : m)),
    };
    return route.fulfill({ json: { ...lmStudio, ...body, id } });
  });
  return mock;
}
