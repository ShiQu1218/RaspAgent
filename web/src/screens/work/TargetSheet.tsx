import { useEffect, useState } from "react";
import { api } from "../../api/client";
import { fill, useI18n } from "../../i18n";
import { Button, Field, ListGroup, ListRow } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { fetchOptions, realChoices, rememberedOptions, type AssistantOptions } from "./assistantModels";
import type { Schemas, Target } from "./data";

export function TargetSheet({ agents, engines, models, current, onPick, onClose, onRefresh }: {
  agents: Schemas["Agent"][]; engines: Schemas["Engine"][]; models: Schemas["LocalModel"][]; current?: Target | null;
  onPick: (target: Target) => void; onClose: () => void; onRefresh: () => void;
}) {
  const { t } = useI18n();
  const [assistant, setAssistant] = useState<Schemas["Agent"] | null>(null);
  const [direct, setDirect] = useState<Schemas["Engine"] | null>(null);
  const [modelId, setModelId] = useState("");
  const [reasoning, setReasoning] = useState("");
  const [typed, setTyped] = useState("");
  const [engineId, setEngineId] = useState(engines[0]?.id ?? "");
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [offered, setOffered] = useState<{ options: AssistantOptions; loading?: boolean; failed?: boolean }>({ options: {} });
  const [thinking, setThinking] = useState("");
  useEffect(() => {
    if (!assistant) return;
    setThinking(current?.id === assistant.id ? current.assistantThinking?.value ?? "" : "");
    const remembered = rememberedOptions(assistant.id);
    if (remembered) { setOffered({ options: remembered }); return; }
    let live = true;
    setOffered({ options: {}, loading: true });
    fetchOptions(assistant).then(
      (options) => { if (live) setOffered({ options }); },
      () => { if (live) setOffered({ options: {}, failed: true }); },
    );
    return () => { live = false; };
  }, [assistant, current]);
  const thinkingOption = offered.options.thinking;
  const thinkingChoice = thinkingOption && realChoices(thinkingOption).find((choice) => choice.value === thinking);
  const assistantThinking = thinkingOption && thinkingChoice ? { assistantThinking: { optionId: thinkingOption.id, value: thinkingChoice.value, name: thinkingChoice.name } } : {};
  const modelOption = offered.options.model;
  const modelList = modelOption ? realChoices(modelOption) : [];
  const act = async (id: string, action: string) => {
    setBusy(true); setFailure(null);
    try { await api(`/engines/${encodeURIComponent(id)}/${action}`, { method: "POST" }); onRefresh(); }
    catch (error) { setFailure(error instanceof Error ? error.message : t.error.unreachable); }
    finally { setBusy(false); }
  };
  return <Sheet title={assistant ? fill(t.chat.pickModel, { agent: assistant.name }) : t.work.chooseTarget} onClose={onClose}>
    {failure && <p className="alert" role="alert">{failure}</p>}
    {direct ? <>
      <Button variant="ghost" onClick={() => setDirect(null)}>{t.chat.back}</Button>
      <Field label={t.chat.model}><select className="input" aria-label={t.chat.model} value={modelId} onChange={(event) => { setModelId(event.target.value); setReasoning(""); }}><option value="">{t.chat.defaultChoice}</option>{models.filter((model) => model.engineId === direct.id).map((model) => <option key={model.id}>{model.id}</option>)}</select></Field>
      {!!models.find((model) => model.engineId === direct.id && model.id === modelId)?.reasoningOptions?.length && <Field label={t.chat.thinking}><select className="input" aria-label={t.chat.thinking} value={reasoning} onChange={(event) => setReasoning(event.target.value)}><option value="">{t.chat.defaultChoice}</option>{models.find((model) => model.engineId === direct.id && model.id === modelId)?.reasoningOptions?.map((value) => <option key={value}>{value}</option>)}</select></Field>}
      <Button onClick={() => onPick({ kind: "model", id: direct.id, ...(modelId ? { model: { engineId: direct.id, id: modelId } } : {}), ...(reasoning ? { reasoning } : {}) })}>{t.chat.useTyped}</Button>
    </> : assistant ? <>
      <Button variant="ghost" onClick={() => setAssistant(null)}>{t.chat.back}</Button>
      {thinkingOption && <Field label={t.chat.thinking}><select className="input" aria-label={t.chat.thinking} value={thinking} onChange={(event) => setThinking(event.target.value)}><option value="">{t.chat.defaultChoice}</option>{realChoices(thinkingOption).map((choice) => <option key={choice.value} value={choice.value}>{choice.name}</option>)}</select></Field>}
      <ListGroup><ListRow label={t.chat.ownModel} onClick={() => onPick({ kind: "assistant", id: assistant.id, ...assistantThinking })} /></ListGroup>
      {offered.loading && <p className="meta" role="status">{t.chat.loadingModels}</p>}
      {offered.failed && <p className="meta">{t.chat.modelsUnavailable}</p>}
      {modelOption && modelList.length > 0 && <ListGroup title={t.chat.assistantModels}>
        {modelList.map((choice) => <ListRow key={choice.value} testId="assistant-model-choice" label={choice.name} detail={choice.description} onClick={() => onPick({ kind: "assistant", id: assistant.id, assistantModel: { optionId: modelOption.id, value: choice.value, name: choice.name }, ...assistantThinking })} />)}
      </ListGroup>}
      {models.length > 0 && <ListGroup title={t.work.models}>
        {models.map((model) => <ListRow key={`${model.engineId}/${model.id}`} testId="model-choice" label={model.id} detail={model.engineName} onClick={() => onPick({ kind: "assistant", id: assistant.id, model: { engineId: model.engineId, id: model.id } })} />)}
      </ListGroup>}
      {engines.length > 0 && <form onSubmit={(event) => { event.preventDefault(); if (typed.trim()) onPick({ kind: "assistant", id: assistant.id, model: { engineId, id: typed.trim() } }); }}>
        <Field label={t.chat.typedModel}><input className="input mono" value={typed} onChange={(event) => setTyped(event.target.value)} spellCheck={false} autoCapitalize="off" /></Field>
        {engines.length > 1 && <Field label={t.chat.engine}><select className="input" value={engineId} onChange={(event) => setEngineId(event.target.value)}>{engines.map((engine) => <option key={engine.id} value={engine.id}>{engine.name}</option>)}</select></Field>}
        <Button type="submit" disabled={!typed.trim()}>{t.chat.useTyped}</Button>
      </form>}
    </> : <>
      <ListGroup title={t.work.assistants}>{agents.map((agent) => <ListRow key={agent.id} testId="agent-choice" label={agent.name} detail={agent.host === "pc" ? t.pc : t.pi} onClick={() => setAssistant(agent)} />)}</ListGroup>
      <ListGroup title={t.work.models}>{engines.map((engine) => <li key={engine.id}><div className="work-target-row">
        <Button variant="ghost" data-testid="engine-choice" onClick={() => setDirect(engine)}>{engine.name}</Button>
        <span className="meta mono">{t.work.modelState[engine.status.state]}</span>
        <Button disabled={busy} onClick={() => void act(engine.id, ["ready", "starting"].includes(engine.status.state) ? "stop" : "start")}>{["ready", "starting"].includes(engine.status.state) ? t.work.stopModel : t.work.startModel}</Button>
      </div></li>)}</ListGroup>
    </>}
    <Button variant="ghost" onClick={onClose}>{t.action.cancel}</Button>
  </Sheet>;
}
