import type { Edge, Node } from "@xyflow/react";
import type { components } from "../../api/schema";
import { computerLabel, type Topology } from "./model";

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

export type FrameData = { title: string; computerId: number | null; state?: string; empty: boolean };
export type AssistantData = { assistant: Assistant; model?: Model; grants: Grant[]; computers: Topology["computers"]; offline: boolean };
export type ModelData = { model: Model; usedBy: number; offline: boolean };
export type OperateData = { grant: Grant; side: "left" | "right"; lane: number };
export type ModelLinkData = { assistant: Assistant; model: Model };

export type FrameNode = Node<FrameData, "frame">;
export type AssistantNode = Node<AssistantData, "assistant">;
export type ModelNode = Node<ModelData, "model">;
export type TopologyNode = FrameNode | AssistantNode | ModelNode;

export interface FrameBox extends XY {
  key: string;
  height: number;
}

export const frameKeyOf = (host: string, computerId?: number) => (host === "pi" ? "pi" : `computer:${computerId ?? 0}`);

const cardHeight = (rows: number) => CARD_HEAD + rows * ROW + CARD_FOOT;

/** Pi in the left column, computers stacked in id order in the next column. */
export function defaultPositions(data: Topology, heights: Record<string, number>): Record<string, XY> {
  const positions: Record<string, XY> = { pi: { x: 0, y: 0 } };
  let y = 0;
  for (const c of [...data.computers].sort((a, b) => a.id - b.id)) {
    const key = `computer:${c.id}`;
    positions[key] = { x: FRAME_W + GUTTER, y };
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

export function buildGraph(data: Topology, saved: Record<string, XY>, piTitle: string): Graph {
  const computers = new Map(data.computers.map((c) => [c.id, c]));
  const keys = ["pi", ...data.computers.map((c) => `computer:${c.id}`)];
  const placed = (host: string, computerId?: number) => keys.includes(frameKeyOf(host, computerId));
  const grantsOf = (a: Assistant) => data.grants.filter((g) => g.agentId === a.id && computers.has(g.computerId));
  const modelOf = (a: Assistant) => data.models.find((m) => m.id === a.engineId && placed(m.host, m.computerId));

  const cards = new Map<string, TopologyNode[]>(keys.map((key) => [key, []]));
  const heights: Record<string, number> = {};
  for (const key of keys) {
    const offline = key !== "pi" && computers.get(Number(key.slice(9)))?.state !== "online-ready";
    let y = HEADER + FRAME_PAD;
    const push = (node: TopologyNode, rows: number) => {
      cards.get(key)!.push({ ...node, parentId: key, position: { x: FRAME_PAD, y }, width: CARD_W, height: cardHeight(rows) });
      y += cardHeight(rows) + CARD_GAP;
    };
    for (const a of data.assistants.filter((item) => frameKeyOf(item.host, item.computerId) === key)) {
      const grants = grantsOf(a);
      push({ id: `assistant:${a.id}`, type: "assistant", position: { x: 0, y: 0 }, data: { assistant: a, model: modelOf(a), grants, computers: data.computers, offline } }, 1 + grants.length);
    }
    for (const m of data.models.filter((item) => frameKeyOf(item.host, item.computerId) === key)) {
      const usedBy = data.assistants.filter((a) => a.engineId === m.id).length;
      push({ id: `model:${m.id}`, type: "model", position: { x: 0, y: 0 }, data: { model: m, usedBy, offline } }, 1);
    }
    heights[key] = cards.get(key)!.length ? y - CARD_GAP + FRAME_PAD : HEADER + FRAME_PAD + SLOT_H + FRAME_PAD;
  }

  const positions = { ...defaultPositions(data, heights), ...saved };
  const frames: FrameBox[] = keys.map((key) => ({ key, ...positions[key], height: heights[key] }));
  const nodes: TopologyNode[] = keys.flatMap((key, index) => {
    const computer = index === 0 ? undefined : data.computers[index - 1];
    const frame: FrameNode = {
      id: key,
      type: "frame",
      position: positions[key],
      width: FRAME_W,
      height: heights[key],
      data: { title: computer ? computerLabel(computer) : piTitle, computerId: computer?.id ?? null, state: computer?.state, empty: cards.get(key)!.length === 0 },
    };
    return [frame, ...cards.get(key)!];
  });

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
      const side = source === "pi" ? "left" : "right";
      edges.push({ id: `operate:${a.id}:${grant.computerId}`, type: "operate", source: `assistant:${a.id}`, sourceHandle: `op-${grant.computerId}`, target: `computer:${grant.computerId}`, targetHandle: side, data: { grant, side, lane: lanes[side]++ } });
    }
  }
  const right = Math.max(...frames.map((f) => f.x + FRAME_W)) + (lanes.right ? GUTTER : 0);
  const top = Math.min(...frames.map((f) => f.y));
  const left = Math.min(...frames.map((f) => f.x));
  const bottom = Math.max(...frames.map((f) => f.y + f.height));
  return { nodes, edges, frames, heights, bounds: { x: left, y: top, width: right - left, height: bottom - top } };
}
