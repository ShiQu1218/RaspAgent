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

type Assistant = Schemas["Agent"];
type Model = Topology["models"][number];

/** Where a card should move: the Pi, or a computer id. */
export type Place = "pi" | number;

/** The full definition an agent PUT needs, with the topology edit applied. */
export function agentBody(a: Assistant, change: { place?: Place; engineId?: string }) {
  const place = change.place ?? (a.host === "pi" ? "pi" : (a.computerId ?? 0));
  const engineId = change.engineId ?? a.engineId;
  return {
    name: a.name,
    host: place === "pi" ? ("pi" as const) : ("pc" as const),
    start: a.start,
    ...(place === "pi" ? {} : { computerId: place }),
    ...(engineId !== undefined ? { engineId } : {}),
    ...(a.workingDir ? { workingDir: a.workingDir } : {}),
    ...(a.attachmentFolder ? { attachmentFolder: a.attachmentFolder } : {}),
    ...(a.reasoningParameter ? { reasoningParameter: a.reasoningParameter } : {}),
    ...(a.localModelEnv && Object.keys(a.localModelEnv).length ? { localModelEnv: a.localModelEnv } : {}),
    // The drag or connection itself is the owner's confirmation.
    confirmed: true,
  };
}

/** Pi models serve every assistant; a computer's model only serves assistants on that computer. */
export function modelUsable(a: Assistant, m: Model): boolean {
  return m.host === "pi" || (a.host === "pc" && m.computerId === a.computerId);
}
