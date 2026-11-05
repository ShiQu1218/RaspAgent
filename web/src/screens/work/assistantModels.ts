import { api, computerStorageKey } from "../../api/client";
import type { Schemas } from "./data";
import type { Messages } from "../../i18n/en";
import type { ConfigOption } from "./sessionState";

/** What an assistant offers before it starts. Either part may be missing. */
export interface AssistantOptions { model?: ConfigOption; thinking?: ConfigOption; permission?: ConfigOption }

const storageKey = (agentId: string) => computerStorageKey(`work:options:${agentId}`);
const knownKey = (agentId: string) => computerStorageKey(`work:options-known:${agentId}`);
/** Whether this assistant has reported its options, including an assistant that has none. */
export const optionsKnown = (agentId: string) => localStorage.getItem(knownKey(agentId)) !== null;
const usable = (options: ConfigOption[], category: string) => options.find((option) => option.category === category && option.options?.length);

export function rememberedOptions(agentId: string): AssistantOptions | null {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey(agentId)) ?? "null") as AssistantOptions | null;
    return Array.isArray(saved?.model?.options) || Array.isArray(saved?.thinking?.options) || Array.isArray(saved?.permission?.options) ? saved : null;
  } catch { return null; }
}

/** Some models report no thinking option, so a part that is absent keeps its remembered value. */
export function rememberOptions(agentId: string, options: ConfigOption[]): AssistantOptions {
  if (options.length) localStorage.setItem(knownKey(agentId), "1");
  const merged = { ...rememberedOptions(agentId) };
  const model = usable(options, "model");
  const thinking = usable(options, "thought_level");
  if (model) merged.model = model;
  if (thinking) merged.thinking = thinking;
  // Keep the first default: a later report may only reflect a choice made for that one task.
  const permission = usable(options, "mode");
  if (permission) merged.permission = { ...permission, currentValue: merged.permission?.currentValue ?? permission.currentValue };
  if (merged.model || merged.thinking || merged.permission) localStorage.setItem(storageKey(agentId), JSON.stringify(merged));
  return merged;
}

/** What the composer shows for a target: the model when one is named, otherwise the assistant. */
export const targetLabel = (assistant: string, model?: string, thinking?: string) => [model || assistant, thinking].filter(Boolean).join(" · ");

export function thinkingName(t: Messages, value: string, name: string): string {
  const levels: Record<string, string | undefined> = t.chat.thinkingLevels;
  return levels[value] ?? name;
}

export const forgetOptions = (agentId: string) => { localStorage.removeItem(storageKey(agentId)); localStorage.removeItem(knownKey(agentId)); };

const inFlight = new Map<string, Promise<AssistantOptions>>();
export function fetchOptions(agent: Schemas["Agent"]): Promise<AssistantOptions> {
  const running = inFlight.get(agent.id);
  if (running) return running;
  const request = probeOptions(agent).finally(() => inFlight.delete(agent.id));
  inFlight.set(agent.id, request);
  return request;
}

/** Discovers options without installing a missing Claude Code CLI. */
async function probeOptions(agent: Schemas["Agent"]): Promise<AssistantOptions> {
  const { id: _id, localModelEnv: _localModelEnv, ...definition } = agent;
  const result = await api<Schemas["AgentTestResult"]>("/agents/test", { method: "POST", body: { ...definition, confirmed: true, autoInstall: false } });
  const options = (result.configOptions ?? []) as ConfigOption[];
  if (!usable(options, "model") && !usable(options, "thought_level") && !usable(options, "mode") && result.error) throw new Error(result.error);
  localStorage.setItem(knownKey(agent.id), "1");
  return rememberOptions(agent.id, options);
}
