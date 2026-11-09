import { describe, expect, it } from "vitest";
import { en } from "../../i18n/en";
import { zhTW } from "../../i18n/zh-TW";
import { buildGraph } from "./graph";
import { agentBody, computerLabel, findingText, modelUsable, peerLink, peerStatus, policySummary, type Topology } from "./model";

const node = { id: 1, mac: "02:00:00:00:00:01", agentUrl: "http://127.0.0.1:41234", state: "online-ready" };
const studio = { id: 2, mac: "aa:bb:cc:dd:ee:02", agentUrl: "https://studio.tail:8443", state: "online-ready" };

const topology: Topology = {
  computers: [node, studio],
  assistants: [{ id: "a1", name: "Claude Code", host: "pc", computerId: 1, start: "claude", localModelEnv: {} }],
  models: [],
  grants: [],
  layout: {},
  finding: { kind: "high-risk-without-approval", agentId: "a1", computerId: 2 },
};

describe("computerLabel", () => {
  it("calls computer 1 this computer and joins the hostname and MAC for others", () => {
    expect(computerLabel(node, en.pc)).toBe("This computer");
    expect(computerLabel(node, zhTW.pc)).toBe("這台電腦");
    expect(computerLabel(studio, en.pc)).toBe("studio.tail / aa:bb:cc:dd:ee:02");
  });
});

describe("policySummary", () => {
  it("lists allowed classes and the ones needing approval in order", () => {
    const policy = { read: "allow", control: "approve", "high-risk": "approve", "engine-config": "deny" } as const;
    expect(policySummary(policy, en)).toEqual({ text: "Read · Control needs approval · High risk needs approval", risky: false });
    expect(policySummary(policy, zhTW)).toEqual({ text: "讀取 · 控制需核准 · 高風險需核准", risky: false });
  });

  it("flags high risk without approval", () => {
    const policy = { read: "allow", control: "allow", "high-risk": "allow", "engine-config": "approve" } as const;
    expect(policySummary(policy, en)).toEqual({ text: "Read · Control · High risk without approval · Model settings needs approval", risky: true });
    expect(policySummary(policy, zhTW)).toEqual({ text: "讀取 · 控制 · 高風險不需核准 · 模型設定需核准", risky: true });
  });

  it("says no access when every class is denied", () => {
    const policy = { read: "deny", control: "deny", "high-risk": "deny", "engine-config": "deny" } as const;
    expect(policySummary(policy, en)).toEqual({ text: "No access", risky: false });
    expect(policySummary(policy, zhTW)).toEqual({ text: "沒有權限", risky: false });
  });
});

describe("findingText", () => {
  it("names the assistant and the computer", () => {
    expect(findingText(topology.finding!, topology, en)).toBe(
      "Claude Code can run high-risk actions on studio.tail / aa:bb:cc:dd:ee:02 without approval.",
    );
    expect(findingText(topology.finding!, topology, zhTW)).toBe("Claude Code 不需核准就能在 studio.tail / aa:bb:cc:dd:ee:02 上執行高風險操作。");
    const local = { ...topology.finding!, computerId: 1 };
    expect(findingText(local, topology, en)).toBe("Claude Code can run high-risk actions on this computer without approval.");
    expect(findingText(local, topology, zhTW)).toBe("Claude Code 不需核准就能在 這台電腦 上執行高風險操作。");
  });

  it("returns nothing when the assistant was deleted", () => {
    expect(findingText(topology.finding!, { ...topology, assistants: [] }, en)).toBe("");
  });
});

describe("topology edits", () => {
  const pc = { id: "a9", name: "Codex", host: "pc" as const, computerId: 2, engineId: "e1", start: "codex", localModelEnv: { TOKEN: "[set]" } };

  it("moves an assistant with its whole definition and keeps the masked secret", () => {
    expect(agentBody(pc, { place: 3 })).toEqual({ name: "Codex", host: "pc", computerId: 3, start: "codex", engineId: "e1", localModelEnv: { TOKEN: "[set]" }, confirmed: true });
    expect(agentBody(pc, { engineId: "" })).toMatchObject({ host: "pc", computerId: 2, engineId: "" });
  });

  it("allows models only on the same computer", () => {
    expect(modelUsable(pc, { id: "e1", name: "LM", host: "pc", computerId: 2 })).toBe(true);
    expect(modelUsable(pc, { id: "e3", name: "LM", host: "pc", computerId: 1 })).toBe(false);
  });

  it("lays out only computers with no Pi frame, honours saved positions and skips links to deleted models", () => {
    const graph = buildGraph({ ...topology, assistants: [pc], models: [] }, { "computer:2": { x: 5, y: 6 } }, en.pc);
    expect(graph.frames.map((f) => [f.key, f.x, f.y])).toEqual([["computer:1", 0, 0], ["computer:2", 5, 6]]);
    expect(graph.nodes.find((n) => n.id === "computer:1")?.data).toMatchObject({ title: "This computer" });
    expect(graph.nodes.find((n) => n.id === "assistant:a9")?.parentId).toBe("computer:2");
    expect(graph.edges).toEqual([]);
  });
});

describe("peerStatus", () => {
  const now = Date.parse("2026-11-09T12:00:00Z");
  const peer = { name: "nas", dnsName: "nas.tail1.ts.net", url: "https://nas.tail1.ts.net:8443", os: "linux", state: "offline", fetchedAt: "2026-11-09T10:00:00Z" };

  it("says nothing for an online peer and when an off one was last seen", () => {
    expect(peerStatus({ ...peer, state: "online" }, en, "en", now)).toBe("");
    expect(peerStatus(peer, en, "en", now)).toBe("Off · last seen 2 hours ago");
    expect(peerStatus({ ...peer, state: "unreachable", fetchedAt: "2026-11-09T11:59:30Z" }, en, "en", now)).toBe("Not answering · last seen 30 seconds ago");
    expect(peerStatus({ ...peer, fetchedAt: undefined }, zhTW, "zh-TW", now)).toBe("已關機");
  });

  it("links only https peers", () => {
    expect(peerLink(peer)).toBe("https://nas.tail1.ts.net:8443/#/topology");
    expect(peerLink({ ...peer, url: "javascript:alert(1)" })).toBeNull();
  });
});
