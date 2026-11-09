import type { Page } from "@playwright/test";
import type { components } from "../../src/api/schema";
import { claude, hermes } from "./agents-mock";

type Schemas = components["schemas"];

const reviewed: Schemas["GrantPolicy"] = { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" };

export const studio: Schemas["TopologyComputer"] = { id: 1, mac: "aa:bb:cc:dd:ee:01", agentUrl: "https://studio:8443", state: "online-ready" };
export const laptop: Schemas["TopologyComputer"] = { id: 2, mac: "aa:bb:cc:dd:ee:02", agentUrl: "https://laptop:8443", state: "offline" };

export function sampleTopology(): Schemas["Topology"] {
  return {
    computers: [studio, laptop],
    assistants: [
      { ...hermes, engineId: "e2" },
      { ...claude, computerId: 1, engineId: "e1" },
    ],
    models: [
      { id: "e1", name: "LM Studio", host: "pc", computerId: 1 },
      { id: "e2", name: "Ollama", host: "pi" },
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

export interface TopologyMock {
  topology: Schemas["Topology"];
  fetches: number;
  grantPuts: { path: string; body: { policy: Schemas["GrantPolicy"] } }[];
}

export async function mockTopology(page: Page, topology = sampleTopology()): Promise<TopologyMock> {
  const mock: TopologyMock = { topology, fetches: 0, grantPuts: [] };
  await page.route("**/api/v1/topology", (route) => {
    mock.fetches++;
    return route.fulfill({ json: mock.topology });
  });
  await page.route("**/api/v1/grants/*/*", (route) => {
    const path = new URL(route.request().url()).pathname;
    const [agentId, computerId] = path.split("/").slice(-2);
    const body = route.request().postDataJSON() as { policy: Schemas["GrantPolicy"] };
    mock.grantPuts.push({ path, body });
    const grant = { agentId, computerId: Number(computerId), policy: body.policy };
    mock.topology = {
      ...mock.topology,
      grants: mock.topology.grants.map((g) => (g.agentId === agentId && g.computerId === grant.computerId ? grant : g)),
    };
    return route.fulfill({ json: grant });
  });
  return mock;
}
