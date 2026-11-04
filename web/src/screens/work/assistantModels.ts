import { api, computerStorageKey } from "../../api/client";
import type { Schemas } from "./data";
import type { ConfigOption } from "./sessionState";

/** What an assistant offers before it starts. Either part may be missing. */
export interface AssistantOptions { model?: ConfigOption; thinking?: ConfigOption }

const storageKey = (agentId: string) => computerStorageKey(`work:options:${agentId}`);
const usable = (options: ConfigOption[], category: string) => options.find((option) => option.category === category && option.options?.length);

/** Offered choices. "default" is left out because not choosing already means the assistant's default. */
export const realChoices = (option: ConfigOption) => option.options.filter((choice) => choice.value && choice.value !== "default");

export function rememberedOptions(agentId: string): AssistantOptions | null {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey(agentId)) ?? "null") as AssistantOptions | null;
    return Array.isArray(saved?.model?.options) || Array.isArray(saved?.thinking?.options) ? saved : null;
  } catch { return null; }
}

/** Some models report no thinking option, so a part that is absent keeps its remembered value. */
export function rememberOptions(agentId: string, options: ConfigOption[]): AssistantOptions {
  const merged = { ...rememberedOptions(agentId) };
  const model = usable(options, "model");
  const thinking = usable(options, "thought_level");
  if (model) merged.model = model;
  if (thinking) merged.thinking = thinking;
  if (merged.model || merged.thinking) localStorage.setItem(storageKey(agentId), JSON.stringify(merged));
  return merged;
}

export const forgetOptions = (agentId: string) => localStorage.removeItem(storageKey(agentId));

/** Discovers options without installing a missing Claude Code CLI. */
export async function fetchOptions(agent: Schemas["Agent"]): Promise<AssistantOptions> {
  const { id: _id, localModelEnv: _localModelEnv, ...definition } = agent;
  const result = await api<Schemas["AgentTestResult"]>("/agents/test", { method: "POST", body: { ...definition, confirmed: true, autoInstall: false } });
  const options = (result.configOptions ?? []) as ConfigOption[];
  if (!usable(options, "model") && !usable(options, "thought_level") && result.error) throw new Error(result.error);
  return rememberOptions(agent.id, options);
}
