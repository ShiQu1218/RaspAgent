import { computerStorageKey } from "../../api/client";
import { useCallback, useEffect, useState } from "react";
import { api } from "../../api/client";
import { useDrawerButton } from "../../app/Shell";
import { useLiveStatus } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { Button, Disclosure, ScreenHeader } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { Composer } from "./Composer";
import { fetchOptions, optionsKnown, rememberedOptions, targetLabel, thinkingName } from "./assistantModels";
import { PeerAssistants, peersWithAssistants } from "./PeerAssistants";
import { PermissionControl } from "./PermissionControl";
import { TargetSheet } from "./TargetSheet";
import { useSendTask } from "./useSendTask";
import type { Schemas, Target } from "./data";
import "./work.css";

// Asking an assistant for its options starts a process, so a failure is not retried until the next page load.
const probed = new Set<string>();

export function NewTask() {
  const { t } = useI18n();
  const { status, unreachable } = useLiveStatus();
  const [data, setData] = useState<{ agents: Schemas["Agent"][]; engines: Schemas["Engine"][]; models: Schemas["LocalModel"][] } | null>(null);
  const [target, setTarget] = useState<Target | null>(null);
  const [peers, setPeers] = useState<Schemas["Peer"][]>([]);
  const [picking, setPicking] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const { send, progress, error, logs, conflict, resolveConflict } = useSendTask();
  const load = useCallback(() => {
    return Promise.all([api<Schemas["Agent"][]>("/agents"), api<Schemas["Engine"][]>("/engines"), api<Schemas["LocalModel"][]>("/models").catch(() => [])]).then(([agents, engines, models]) => {
      setData({ agents, engines, models }); setFailure(null);
      setTarget((current) => {
        // A link from another node (`#/?agent=<id>`) picks that assistant once, before any saved choice.
        const linked = current ? null : new URLSearchParams(location.hash.split("?")[1] ?? "").get("agent");
        if (linked && agents.some((agent) => agent.id === linked)) return { kind: "assistant", id: linked };
        let saved = current;
        if (!saved) { try { saved = JSON.parse(localStorage.getItem(computerStorageKey("work:target")) ?? "null") as Target | null; } catch { /* A stale preference falls back to the first available target. */ } }
        if (saved && (saved.kind === "assistant" ? agents : engines).some((item) => item.id === saved.id)) return saved;
        return agents[0] ? { kind: "assistant", id: agents[0].id } : engines[0] ? { kind: "model", id: engines[0].id } : null;
      });
    }, () => setFailure(t.error.unreachable));
  }, [t]);
  useEffect(() => { void load(); }, [load]);
  // Peers are a node-level list; without them the screen works as before.
  useEffect(() => { void api<Schemas["Peer"][]>("/peers", { computer: 1 }).then((list) => setPeers(Array.isArray(list) ? list : []), () => undefined); }, []);
  const [, setProbedAt] = useState(0);
  const assistantId = target?.kind === "assistant" ? target.id : null;
  const online = status?.pc.state === "online-ready";
  useEffect(() => {
    const agent = data?.agents.find((item) => item.id === assistantId);
    if (!agent || !online || optionsKnown(agent.id) || probed.has(agent.id)) return;
    probed.add(agent.id);
    // The control stays hidden when the assistant cannot say; the picker reports that failure.
    void fetchOptions(agent).then(() => setProbedAt(Date.now()), () => undefined);
  }, [data, assistantId, online]);
  const permissionOption = assistantId ? rememberedOptions(assistantId)?.permission : undefined;
  // Only a mode this assistant offers is shown, and what is shown is what gets sent: never a hidden saved bypass.
  const permissionChoice = permissionOption?.options.find((choice) => choice.value === (permissionOption.options.some((item) => item.value === target?.assistantPermission?.value) ? target?.assistantPermission?.value : permissionOption.currentValue));
  const remember = (next: Target) => { localStorage.setItem(computerStorageKey("work:target"), JSON.stringify(next)); setTarget(next); };
  const withPermission = ({ assistantPermission: _saved, ...rest }: Target): Target => (permissionOption && permissionChoice ? { ...rest, assistantPermission: { optionId: permissionOption.id, value: permissionChoice.value, name: permissionChoice.name } } : rest);
  const targetName = target && data ? (target.kind === "assistant" ? data.agents : data.engines).find((item) => item.id === target.id)?.name ?? "" : "";
  const name = targetLabel(targetName, target?.assistantModel?.name ?? target?.model?.id, target?.assistantThinking && thinkingName(t, target.assistantThinking.value, target.assistantThinking.name));
  const pcState = status?.pc.state ?? "unknown";
  return <><ScreenHeader menuButton={useDrawerButton()} /><div className="page work-page">
    <div className="work-intro"><h1 className="headline">{t.work.headline}</h1>
      <p className="meta" role="status">{progress ?? (unreachable ? t.error.unreachable : ["offline", "wake-timeout"].includes(pcState) ? t.work.wakeHint : t.state[pcState])}</p>
      {(error || failure) && <p className="alert" role="alert">{t.work.sendFailed} {error || failure}</p>}
      {logs && <Disclosure summary={t.work.details}><pre className="mono" data-testid="engine-logs">{logs.join("\n")}</pre><p className="meta">{t.chat.contextHint}</p></Disclosure>}
    </div>
    {data && !target ? peersWithAssistants(peers).length ? <PeerAssistants peers={peers} /> : <div className="work-first"><p className="meta">{t.work.firstAssistantBody}</p><Button variant="primary" block href="#/settings/assistants/new">{t.work.firstAssistant}</Button></div> : target && <Composer model={target.kind === "model"} disabled={!!progress} target={name} onTarget={() => setPicking(true)} permission={permissionOption && permissionChoice && <PermissionControl option={permissionOption} value={permissionChoice.value} disabled={!!progress} onPick={(value, label) => remember({ ...target, assistantPermission: { optionId: permissionOption.id, value, name: label } })} />} onSend={(text, attachments) => send(text, withPermission(target), attachments)} />}
    {picking && data && <TargetSheet {...data} peers={peers} current={target} onRefresh={() => void load()} onClose={() => setPicking(false)} onPick={(next) => remember(next.kind === "assistant" && target?.kind === "assistant" && next.id === target.id && target.assistantPermission ? { ...next, assistantPermission: target.assistantPermission } : next)} />}
    {conflict && <Sheet title={t.chat.conflictTitle} onClose={() => resolveConflict(false)}><p>{fill(t.chat.conflictBody, { agent: conflict.agentName, model: conflict.modelId ?? "" })}</p><div className="sheet-actions"><Button onClick={() => resolveConflict(false)}>{t.action.cancel}</Button><Button variant="danger" onClick={() => resolveConflict(true)}>{t.chat.conflictConfirm}</Button></div></Sheet>}
  </div></>;
}
