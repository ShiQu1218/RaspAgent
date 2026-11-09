import type { components } from "../../api/schema";
import { fill } from "../../i18n";
import type { Messages } from "../../i18n/en";

type Schemas = components["schemas"];
export type Topology = Schemas["Topology"];
export type Finding = Schemas["TopologyFinding"];
export type Policy = Schemas["AiPolicy"];
export type Strings = Messages;

const CLASSES = ["read", "control", "high-risk", "engine-config"] as const;

/** Computer 1 is the node serving this page; others are named by hostname and MAC. */
export function computerLabel(c: { id: number; agentUrl: string; mac: string }, self: string): string {
  if (c.id === 1) return self;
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
  return fill(t.topology.finding, { assistant: assistant.name, computer: computerLabel(computer, t.thisComputer) });
}

type Assistant = Schemas["Agent"];
type Model = Topology["models"][number];

/** Where a card should move: a computer id. */
export type Place = number;

/** The full definition an agent PUT needs, with the topology edit applied. */
export function agentBody(a: Assistant, change: { place?: Place; engineId?: string }) {
  const place = change.place ?? a.computerId ?? 0;
  const engineId = change.engineId ?? a.engineId;
  return {
    name: a.name,
    host: "pc" as const,
    computerId: place,
    start: a.start,
    ...(engineId !== undefined ? { engineId } : {}),
    ...(a.workingDir ? { workingDir: a.workingDir } : {}),
    ...(a.attachmentFolder ? { attachmentFolder: a.attachmentFolder } : {}),
    ...(a.reasoningParameter ? { reasoningParameter: a.reasoningParameter } : {}),
    ...(a.localModelEnv && Object.keys(a.localModelEnv).length ? { localModelEnv: a.localModelEnv } : {}),
    // The drag or connection itself is the owner's confirmation.
    confirmed: true,
  };
}

/** A computer's model only serves assistants on that computer. */
export function modelUsable(a: Assistant, m: Model): boolean {
  return a.host === "pc" && m.host === "pc" && m.computerId === a.computerId;
}

export type Peer = Schemas["Peer"];

const UNITS = [
  ["day", 86_400],
  ["hour", 3_600],
  ["minute", 60],
] as const;

/** "2 hours ago" in the page language. */
export function relativeTime(iso: string, lang: string, now = Date.now()): string {
  const seconds = (Date.parse(iso) - now) / 1000;
  const format = new Intl.RelativeTimeFormat(lang, { numeric: "auto" });
  for (const [unit, size] of UNITS) if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit);
  return format.format(Math.round(seconds), "second");
}

/** The frame badge: empty when online, otherwise why it is stale and since when. */
export function peerStatus(p: Peer, t: Strings, lang: string, now = Date.now()): string {
  if (p.state === "online") return "";
  const state = p.state === "offline" ? t.topology.off : t.topology.notAnswering;
  return p.fetchedAt ? fill(t.topology.lastSeen, { state, time: relativeTime(p.fetchedAt, lang, now) }) : state;
}

/** Only an https peer URL becomes a link; anything else could run script. */
export const peerLink = (p: Peer) => (p.url.startsWith("https://") ? `${p.url}/#/topology` : null);

export type RemoteGrant = Schemas["RemoteGrant"];

/** A May operate link: to a computer of this node, or to another node (`peer` is its dnsName). */
export interface GrantRef {
  agentId: string;
  computerId?: number;
  peer?: string;
}

/** Where a grant is saved; another node's grants go through this node, which forwards them. */
export const grantPath = (g: GrantRef) =>
  g.peer ? `/peers/${encodeURIComponent(g.peer)}/remote-grants/${encodeURIComponent(g.agentId)}` : `/grants/${encodeURIComponent(g.agentId)}/${g.computerId}`;

/** Only an online peer answers, so only then can its grants change. */
export const peerEditable = (p: Peer) => p.state === "online";

const GIB = 1024 ** 3;
/** Bytes as GB with one decimal, dropping ".0": 6.1, 16. */
const gb = (bytes: number) => (bytes / GIB).toFixed(1).replace(/\.0$/, "");

/** "CPU 23% · Memory 6.1 / 16 GB"; a part whose value is null is left out. */
export function peerMetrics(m: Schemas["HostMetrics"], t: Strings): string {
  const parts: string[] = [];
  if (m.cpuPercent != null) parts.push(`${t.metrics.cpu} ${Math.round(m.cpuPercent)}%`);
  if (m.memoryUsedBytes != null && m.memoryTotalBytes) parts.push(`${t.metrics.memory} ${gb(m.memoryUsedBytes)} / ${gb(m.memoryTotalBytes)} GB`);
  return parts.join(" · ");
}

/** Wake shows for a peer that is not online, when this node has the wol plugin. */
export const peerWakeable = (p: Peer, data: Topology) => p.state !== "online" && !!data.node?.plugins.includes("wol");
