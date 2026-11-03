import { api } from "../../api/client";
import type { Schemas } from "./data";
import type { ConfigOption } from "./sessionState";

const storageKey = (agentId: string) => `work:models:${agentId}`;
const findModelOption = (options: ConfigOption[]) => options.find((option) => option.category === "model" && option.options?.length);

/** Offered model choices. "default" is left out because the assistant's own model already covers it. */
export const modelChoices = (option: ConfigOption) => option.options.filter((choice) => choice.value && choice.value !== "default");

export function rememberModels(agentId: string, options: ConfigOption[]) {
  const option = findModelOption(options);
  if (option) localStorage.setItem(storageKey(agentId), JSON.stringify(option));
}

export function rememberedModels(agentId: string): ConfigOption | null {
  try {
    const option = JSON.parse(localStorage.getItem(storageKey(agentId)) ?? "null") as ConfigOption | null;
    return Array.isArray(option?.options) ? option : null;
  } catch { return null; }
}

export const forgetModels = (agentId: string) => localStorage.removeItem(storageKey(agentId));

/** Starts the assistant briefly without sending any prompt; it only reports its options. */
export async function fetchModels(agent: Schemas["Agent"]): Promise<ConfigOption | null> {
  const { id: _id, localModelEnv: _localModelEnv, ...definition } = agent;
  const result = await api<Schemas["AgentTestResult"]>("/agents/test", { method: "POST", body: { ...definition, confirmed: true } });
  const options = (result.configOptions ?? []) as ConfigOption[];
  rememberModels(agent.id, options);
  const option = findModelOption(options);
  if (!option && result.error) throw new Error(result.error);
  return option ?? null;
}
