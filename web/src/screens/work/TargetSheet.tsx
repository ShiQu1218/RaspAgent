import { useEffect, useState } from "react";
import { api } from "../../api/client";
import { useI18n } from "../../i18n";
import { Button, Field, ListGroup, ListRow } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { fetchOptions, rememberedOptions, type AssistantOptions } from "./assistantModels";
import type { Schemas, Target } from "./data";
import { PeerAssistants } from "./PeerAssistants";
import { ModelChoices, SelectedMark, ThinkingChoices } from "./ModelChoices";

/** Everything sits on one screen: who does the work, which model, how hard it thinks. Each tap applies at once. */
export function TargetSheet({ agents, engines, models, peers = [], current, onPick, onClose, onRefresh }: {
  agents: Schemas["Agent"][]; engines: Schemas["Engine"][]; models: Schemas["LocalModel"][]; peers?: Schemas["Peer"][]; current?: Target | null;
  onPick: (target: Target) => void; onClose: () => void; onRefresh: () => void;
}) {
  const { t } = useI18n();
  const [assistant, setAssistant] = useState<Schemas["Agent"] | null>(() => (current?.kind === "model" ? null : agents.find((agent) => agent.id === current?.id) ?? agents[0] ?? null));
  const [direct, setDirect] = useState<Schemas["Engine"] | null>(null);
  const [modelId, setModelId] = useState("");
  const [reasoning, setReasoning] = useState("");
  const [typed, setTyped] = useState("");
  const [engineId, setEngineId] = useState(engines[0]?.id ?? "");
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [offered, setOffered] = useState<{ options: AssistantOptions; loading?: boolean; failed?: boolean }>({ options: {} });
  useEffect(() => {
    if (!assistant) return;
    const remembered = rememberedOptions(assistant.id);
    if (remembered) { setOffered({ options: remembered }); return; }
    let live = true;
    setOffered({ options: {}, loading: true });
    fetchOptions(assistant).then(
      (options) => { if (live) setOffered({ options }); },
      () => { if (live) setOffered({ options: {}, failed: true }); },
    );
    return () => { live = false; };
  }, [assistant]);
  const chosen = assistant && current?.kind === "assistant" && current.id === assistant.id ? current : null;
  const base: Target | null = assistant && { kind: "assistant", id: assistant.id };
  const keptThinking = chosen?.assistantThinking ? { assistantThinking: chosen.assistantThinking } : {};
  const modelOption = offered.options.model;
  const thinkingOption = offered.options.thinking;
  const hasOwnModels = !!modelOption?.options.some((choice) => choice.value && choice.value !== "default");
  const act = async (id: string, action: string) => {
    setBusy(true); setFailure(null);
    try { await api(`/engines/${encodeURIComponent(id)}/${action}`, { method: "POST" }); onRefresh(); }
    catch (error) { setFailure(error instanceof Error ? error.message : t.error.unreachable); }
    finally { setBusy(false); }
  };
  const close = (target: Target) => { onPick(target); onClose(); };
  const chooseAssistant = (agent: Schemas["Agent"]) => {
    setAssistant(agent);
    if (chosen?.id !== agent.id) onPick({ kind: "assistant", id: agent.id });
  };
  if (direct) return <Sheet title={direct.name} onClose={onClose}>
    {failure && <p className="alert" role="alert">{failure}</p>}
    <Button variant="ghost" onClick={() => setDirect(null)}>{t.chat.back}</Button>
    <Field label={t.chat.model}><select className="input" aria-label={t.chat.model} value={modelId} onChange={(event) => { setModelId(event.target.value); setReasoning(""); }}><option value="">{t.chat.defaultChoice}</option>{models.filter((model) => model.engineId === direct.id).map((model) => <option key={model.id}>{model.id}</option>)}</select></Field>
    {!!models.find((model) => model.engineId === direct.id && model.id === modelId)?.reasoningOptions?.length && <Field label={t.chat.thinking}><select className="input" aria-label={t.chat.thinking} value={reasoning} onChange={(event) => setReasoning(event.target.value)}><option value="">{t.chat.defaultChoice}</option>{models.find((model) => model.engineId === direct.id && model.id === modelId)?.reasoningOptions?.map((value) => <option key={value}>{value}</option>)}</select></Field>}
    <Button onClick={() => close({ kind: "model", id: direct.id, ...(modelId ? { model: { engineId: direct.id, id: modelId } } : {}), ...(reasoning ? { reasoning } : {}) })}>{t.chat.useTyped}</Button>
  </Sheet>;
  return <Sheet title={t.work.chooseTarget} onClose={onClose}>
    {failure && <p className="alert" role="alert">{failure}</p>}
    {(agents.length > 1 || !assistant) && agents.length > 0 && <div className="choice-list"><ListGroup title={t.chat.whoWorks}>{agents.map((agent) => <ListRow key={agent.id} testId="agent-choice" label={agent.name} detail={t.pc} trailing={agent.id === assistant?.id ? <SelectedMark /> : undefined} onClick={() => chooseAssistant(agent)} />)}</ListGroup></div>}
    <PeerAssistants peers={peers} />
    {offered.loading && <p className="meta" role="status">{t.chat.loadingModels}</p>}
    {offered.failed && <p className="meta">{t.chat.modelsUnavailable}</p>}
    {base && modelOption && hasOwnModels && <ModelChoices option={modelOption} value={chosen?.model ? "local" : chosen?.assistantModel?.value ?? ""} onPick={(value, name) => close({ ...base, ...(value && value !== "default" ? { assistantModel: { optionId: modelOption.id, value, name } } : {}), ...keptThinking })} />}
    {chosen && !chosen.model && thinkingOption && <ThinkingChoices option={thinkingOption} value={chosen.assistantThinking?.value ?? ""} onPick={(value, name) => { const { assistantThinking: _previous, ...rest } = chosen; onPick({ ...rest, ...(value && value !== "default" ? { assistantThinking: { optionId: thinkingOption.id, value, name } } : {}) }); }} />}
    <details className="disclosure" open={!hasOwnModels || !!chosen?.model || current?.kind === "model"}>
      <summary>{t.chat.localAndMore}</summary>
      <div className="target-advanced">
        {base && models.length > 0 && <ListGroup title={t.chat.localForAssistant}>
          {models.map((model) => <ListRow key={`${model.engineId}/${model.id}`} testId="model-choice" label={model.id} detail={model.engineName} trailing={chosen?.model?.engineId === model.engineId && chosen.model.id === model.id ? <SelectedMark /> : undefined} onClick={() => close({ ...base, model: { engineId: model.engineId, id: model.id } })} />)}
        </ListGroup>}
        {base && engines.length > 0 && <form onSubmit={(event) => { event.preventDefault(); if (typed.trim()) close({ ...base, model: { engineId, id: typed.trim() } }); }}>
          <Field label={t.chat.typedModel}><input className="input mono" value={typed} onChange={(event) => setTyped(event.target.value)} spellCheck={false} autoCapitalize="off" /></Field>
          {engines.length > 1 && <Field label={t.chat.engine}><select className="input" value={engineId} onChange={(event) => setEngineId(event.target.value)}>{engines.map((engine) => <option key={engine.id} value={engine.id}>{engine.name}</option>)}</select></Field>}
          <Button type="submit" disabled={!typed.trim()}>{t.chat.useTyped}</Button>
        </form>}
        {engines.length > 0 && <ListGroup title={t.chat.chatWithLocal}>{engines.map((engine) => <li key={engine.id}><div className="work-target-row">
          <Button variant="ghost" data-testid="engine-choice" onClick={() => setDirect(engine)}>{engine.name}</Button>
          <span className="meta mono">{t.work.modelState[engine.status.state]}</span>
          <Button disabled={busy} onClick={() => void act(engine.id, ["ready", "starting"].includes(engine.status.state) ? "stop" : "start")}>{["ready", "starting"].includes(engine.status.state) ? t.work.stopModel : t.work.startModel}</Button>
        </div></li>)}</ListGroup>}
      </div>
    </details>
    <Button block onClick={onClose}>{t.work.done}</Button>
  </Sheet>;
}
