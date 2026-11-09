import type { components } from "../../api/schema";
import { fill } from "../../i18n";
import type { Messages } from "../../i18n/en";

type Schemas = components["schemas"];
export type Topology = Schemas["Topology"];
export type Finding = Schemas["TopologyFinding"];
export type Policy = Schemas["AiPolicy"];
export type Strings = Messages;

const CLASSES = ["read", "control", "high-risk", "engine-config"] as const;

/** The same label ComputerPicker shows. */
export function computerLabel(c: { agentUrl: string; mac: string }): string {
  let host = c.agentUrl;
  try {
    host = new URL(c.agentUrl).hostname;
  } catch {
    // A malformed URL from the Hub still gets a readable label.
  }
  return `${host} / ${c.mac}`;
}

export function policySummary(p: Policy, t: Strings): { text: string; risky: boolean } {
  const s = t.topology;
  const risky = p["high-risk"] === "allow";
  const parts = CLASSES.flatMap((name) => {
    if (p[name] === "deny") return [];
    if (name === "high-risk" && risky) return [s.highRiskAllowed];
    return [p[name] === "allow" ? s.classes[name] : fill(s.needsApproval, { name: s.classes[name] })];
  });
  return { text: parts.length ? parts.join(" · ") : s.noAccess, risky };
}

export function findingText(f: Finding, topology: Topology, t: Strings): string {
  const assistant = topology.assistants.find((a) => a.id === f.agentId);
  const computer = topology.computers.find((c) => c.id === f.computerId);
  if (!assistant || !computer) return "";
  return fill(t.topology.finding, { assistant: assistant.name, computer: computerLabel(computer) });
}
