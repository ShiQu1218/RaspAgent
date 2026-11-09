import type { Edge, Node } from "@xyflow/react";
import type { components } from "../../api/schema";
import { computerLabel, peerWakeable, type GrantRef, type Peer, type Policy, type RemoteGrant, type Topology } from "./model";

type Schemas = components["schemas"];
export type Assistant = Schemas["Agent"];
export type Model = Topology["models"][number];
export type Grant = Schemas["Grant"];
export interface XY {
  x: number;
  y: number;
}

export const CARD_W = 280;
export const FRAME_PAD = 12;
export const FRAME_W = CARD_W + 2 * FRAME_PAD;
const HEADER = 44;
const ROW = 32;
const CARD_HEAD = 48;
const CARD_FOOT = 8;
const CARD_GAP = 12;
const SLOT_H = 88;
/** Room beside a column for the May operate labels; they sit on the links' first segment. */
export const GUTTER = 300;
const FRAME_GAP = 48;
/** A peer frame's header plus its state and link line. */
export const PEER_HEADER = 76;
/** One incoming remote grant on this computer's frame: a sentence and its policy summary. */
export const INCOMING_ROW = 44;
/** A peer frame's Wake button and the line it reports on. */
const WAKE_ROW = 144;

export type FrameData = { title: string; computerId: number; state?: string; empty: boolean; incoming: RemoteGrant[] };
/** `remote` are the other nodes that let this assistant operate them. */
export type AssistantData = { assistant: Assistant; model?: Model; grants: Grant[]; remote: Peer[]; computers: Topology["computers"]; offline: boolean };
export type ModelData = { model: Model; usedBy: number; offline: boolean };
export type OperateData = { link: GrantRef; policy: Policy; side: "left" | "right"; lane: number };
export type ModelLinkData = { assistant: Assistant; model: Model };

export type FrameNode = Node<FrameData, "frame">;
export type AssistantNode = Node<AssistantData, "assistant">;
export type ModelNode = Node<ModelData, "model">;
export type PeerCard = { kind: "assistant"; assistant: Assistant; model?: Model; grants: Grant[] } | { kind: "model"; model: Model; usedBy: number };
export type PeerData = { peer: Peer; cards: PeerCard[]; wake: boolean };
export type PeerNode = Node<PeerData, "peer">;
export type TopologyNode = FrameNode | AssistantNode | ModelNode | PeerNode;

export interface FrameBox extends XY {
  key: string;
  height: number;
}

export const frameKeyOf = (host: string, computerId?: number) => (host === "pi" ? "pi" : `computer:${computerId ?? 0}`);

export const cardHeight = (rows: number) => CARD_HEAD + rows * ROW + CARD_FOOT;

export const peerKey = (p: Peer) => `peer:${p.dnsName}`;
export const peerCardRows = (c: PeerCard) => (c.kind === "assistant" ? 1 + c.grants.length : 1);

/** A peer's cards in the order a local frame shows them: assistants, then models. */
export function peerCards(p: Peer): PeerCard[] {
  const t = p.topology;
  if (!t) return [];
  const known = new Set(t.computers.map((c) => c.id));
  return [
    ...t.assistants.map((a) => ({
      kind: "assistant" as const,
      assistant: a,
      model: t.models.find((m) => m.id === a.engineId),
      grants: t.grants.filter((g) => g.agentId === a.id && known.has(g.computerId)),
    })),
    ...t.models.map((m) => ({ kind: "model" as const, model: m, usedBy: t.assistants.filter((a) => a.engineId === m.id).length })),
  ];
}

function peerHeight(cards: PeerCard[]): number {
  if (!cards.length) return PEER_HEADER + FRAME_PAD + SLOT_H + FRAME_PAD;
  return PEER_HEADER + FRAME_PAD + cards.reduce((sum, c) => sum + cardHeight(peerCardRows(c)) + CARD_GAP, 0) - CARD_GAP + FRAME_PAD;
}

/** Computers stacked in id order in one column, then the owner's other nodes. */
export function defaultPositions(data: Topology, heights: Record<string, number>, peers: Peer[] = []): Record<string, XY> {
  const positions: Record<string, XY> = {};
  let y = 0;
  const keys = [...[...data.computers].sort((a, b) => a.id - b.id).map((c) => `computer:${c.id}`), ...peers.map(peerKey)];
  for (const key of keys) {
    positions[key] = { x: 0, y };
    y += heights[key] + FRAME_GAP;
  }
  return positions;
}

export interface Graph {
  nodes: TopologyNode[];
  edges: Edge[];
  frames: FrameBox[];
  heights: Record<string, number>;
  /** Frames plus the right gutter when labels sit there; fitView alone only sees nodes. */
  bounds: { x: number; y: number; width: number; height: number };
}

export function buildGraph(data: Topology, saved: Record<string, XY>, selfTitle: string, peers: Peer[] = []): Graph {
  const computers = new Map(data.computers.map((c) => [c.id, c]));
  const keys = data.computers.map((c) => `computer:${c.id}`);
  const placed = (host: string, computerId?: number) => keys.includes(frameKeyOf(host, computerId));
  const grantsOf = (a: Assistant) => data.grants.filter((g) => g.agentId === a.id && computers.has(g.computerId));
  const remoteOf = (a: Assistant) => peers.filter((p) => p.remoteGrants?.some((g) => g.agentId === a.id));
  const incoming = data.remoteGrants ?? [];
  const modelOf = (a: Assistant) => data.models.find((m) => m.id === a.engineId && placed(m.host, m.computerId));

  const cards = new Map<string, TopologyNode[]>(keys.map((key) => [key, []]));
  const heights: Record<string, number> = {};
  for (const key of keys) {
    const offline = computers.get(Number(key.slice(9)))?.state !== "online-ready";
    let y = HEADER + FRAME_PAD;
    const push = (node: TopologyNode, rows: number) => {
      cards.get(key)!.push({ ...node, parentId: key, position: { x: FRAME_PAD, y }, width: CARD_W, height: cardHeight(rows) });
      y += cardHeight(rows) + CARD_GAP;
    };
    for (const a of data.assistants.filter((item) => frameKeyOf(item.host, item.computerId) === key)) {
      const grants = grantsOf(a);
      const remote = remoteOf(a);
      push({ id: `assistant:${a.id}`, type: "assistant", position: { x: 0, y: 0 }, data: { assistant: a, model: modelOf(a), grants, remote, computers: data.computers, offline } }, 1 + grants.length + remote.length);
    }
    for (const m of data.models.filter((item) => frameKeyOf(item.host, item.computerId) === key)) {
      const usedBy = data.assistants.filter((a) => a.engineId === m.id).length;
      push({ id: `model:${m.id}`, type: "model", position: { x: 0, y: 0 }, data: { model: m, usedBy, offline } }, 1);
    }
    heights[key] = cards.get(key)!.length ? y - CARD_GAP + FRAME_PAD : HEADER + FRAME_PAD + SLOT_H + FRAME_PAD;
    if (key === "computer:1" && incoming.length) heights[key] += incoming.length * INCOMING_ROW + FRAME_PAD;
  }

  const peerCardsOf = new Map(peers.map((p) => [peerKey(p), peerCards(p)]));
  for (const p of peers) heights[peerKey(p)] = peerHeight(peerCardsOf.get(peerKey(p))!) + (peerWakeable(p, data) ? WAKE_ROW : 0);

  const positions = { ...defaultPositions(data, heights, peers), ...saved };
  const frames: FrameBox[] = keys.map((key) => ({ key, ...positions[key], height: heights[key] }));
  // Peer frames are drawn and fitted but are never drop targets.
  const peerNodes: PeerNode[] = peers.map((peer) => {
    const key = peerKey(peer);
    return { id: key, type: "peer", position: positions[key], width: FRAME_W, height: heights[key], dragHandle: ".topology-frame-header", data: { peer, cards: peerCardsOf.get(key)!, wake: peerWakeable(peer, data) } };
  });
  const boxes = [...frames, ...peerNodes.map((n) => ({ ...n.position, height: n.height! }))];
  const localNodes: TopologyNode[] = keys.flatMap((key, index) => {
    const computer = data.computers[index];
    const frame: FrameNode = {
      id: key,
      type: "frame",
      position: positions[key],
      width: FRAME_W,
      height: heights[key],
      data: { title: computerLabel(computer, selfTitle), computerId: computer.id, state: computer.state, empty: cards.get(key)!.length === 0, incoming: computer.id === 1 ? incoming : [] },
    };
    return [frame, ...cards.get(key)!];
  });
  const nodes = [...localNodes, ...peerNodes];

  const lanes = { left: 0, right: 0 };
  const edges: Edge[] = [];
  for (const a of data.assistants) {
    const source = frameKeyOf(a.host, a.computerId);
    if (!keys.includes(source)) continue;
    const model = modelOf(a);
    if (model) {
      const same = frameKeyOf(model.host, model.computerId) === source;
      edges.push({ id: `uses:${a.id}`, type: "uses", source: `assistant:${a.id}`, sourceHandle: "model", target: `model:${model.id}`, targetHandle: same ? "in" : "in-right", data: { assistant: a, model } });
    }
    for (const grant of grantsOf(a)) {
      const side = "right";
      const link = { agentId: a.id, computerId: grant.computerId };
      edges.push({ id: `operate:${a.id}:${grant.computerId}`, type: "operate", source: `assistant:${a.id}`, sourceHandle: `op-${grant.computerId}`, target: `computer:${grant.computerId}`, targetHandle: side, data: { link, policy: grant.policy, side, lane: lanes[side]++ } });
    }
    for (const peer of remoteOf(a)) {
      const grant = peer.remoteGrants!.find((g) => g.agentId === a.id)!;
      const link = { agentId: a.id, peer: peer.dnsName };
      edges.push({ id: `operate:${a.id}:${peerKey(peer)}`, type: "operate", source: `assistant:${a.id}`, sourceHandle: `op-${peerKey(peer)}`, target: peerKey(peer), targetHandle: "right", data: { link, policy: grant.policy, side: "right", lane: lanes.right++ } });
    }
  }
  const right = Math.max(...boxes.map((f) => f.x + FRAME_W)) + (lanes.right ? GUTTER : 0);
  const top = Math.min(...boxes.map((f) => f.y));
  const left = Math.min(...boxes.map((f) => f.x));
  const bottom = Math.max(...boxes.map((f) => f.y + f.height));
  return { nodes, edges, frames, heights, bounds: { x: left, y: top, width: right - left, height: bottom - top } };
}
