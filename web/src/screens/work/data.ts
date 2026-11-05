import { api } from "../../api/client";
import type { components } from "../../api/schema";
import { initialState, reduceSession } from "./sessionState";
export type Schemas = components["schemas"];
export type Work = Schemas["WorkRecord"];
export type Target = { kind: "assistant" | "model"; id: string; model?: { engineId: string; id: string }; assistantModel?: AssistantSetting; assistantThinking?: AssistantSetting; assistantPermission?: AssistantSetting; reasoning?: string };
export type AssistantSetting = { optionId: string; value: string; name: string };
export const workChanged = () => window.dispatchEvent(new Event("work-changed"));
export const hasEnded = (work: Work) => !!work.endedAt || ["ended", "closed", "failed"].includes(work.state);
export async function findWork(id: string): Promise<Work> {
  let before: string | null = null;
  do {
    const page: Schemas["WorkPage"] = await api(`/work?limit=100${before ? `&before=${encodeURIComponent(before)}` : ""}`);
    const work = page.items.find((item) => item.id === id);
    if (work) return work;
    before = page.nextBefore;
  } while (before);
  throw new Error("work_not_found");
}
export async function loadHistory(id: string) {
  let state = initialState();
  let after: number | null = 0;
  do {
    const page: Schemas["WorkEventsPage"] = await api(`/work/${encodeURIComponent(id)}/events?after=${after}&limit=200`);
    for (const event of page.items) state = reduceSession(state, { type: "event", event });
    after = page.nextAfter;
  } while (after !== null);
  return { ...state, busy: false };
}
