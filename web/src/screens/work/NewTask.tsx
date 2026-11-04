import { computerStorageKey } from "../../api/client";
import { useCallback, useEffect, useState } from "react";
import { api } from "../../api/client";
import { useDrawerButton } from "../../app/Shell";
import { useLiveStatus } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { Button, Disclosure, ScreenHeader } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { Composer } from "./Composer";
import { TargetSheet } from "./TargetSheet";
import { useSendTask } from "./useSendTask";
import type { Schemas, Target } from "./data";
import "./work.css";

export function NewTask() {
  const { t } = useI18n();
  const { status, unreachable } = useLiveStatus();
  const [data, setData] = useState<{ agents: Schemas["Agent"][]; engines: Schemas["Engine"][]; models: Schemas["LocalModel"][] } | null>(null);
  const [target, setTarget] = useState<Target | null>(null);
  const [picking, setPicking] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const { send, progress, error, logs, conflict, resolveConflict } = useSendTask();
  const load = useCallback(() => {
    return Promise.all([api<Schemas["Agent"][]>("/agents"), api<Schemas["Engine"][]>("/engines"), api<Schemas["LocalModel"][]>("/models").catch(() => [])]).then(([agents, engines, models]) => {
      setData({ agents, engines, models }); setFailure(null);
      setTarget((current) => {
        let saved = current;
        if (!saved) { try { saved = JSON.parse(localStorage.getItem(computerStorageKey("work:target")) ?? "null") as Target | null; } catch { /* A stale preference falls back to the first available target. */ } }
        if (saved && (saved.kind === "assistant" ? agents : engines).some((item) => item.id === saved.id)) return saved;
        return agents[0] ? { kind: "assistant", id: agents[0].id } : engines[0] ? { kind: "model", id: engines[0].id } : null;
      });
    }, () => setFailure(t.error.unreachable));
  }, [t]);
  useEffect(() => { void load(); }, [load]);
  const targetName = target && data ? (target.kind === "assistant" ? data.agents : data.engines).find((item) => item.id === target.id)?.name ?? "" : "";
  const name = [targetName, target?.assistantModel?.name ?? target?.model?.id, target?.assistantThinking?.name].filter(Boolean).join(" · ");
  const pcState = status?.pc.state ?? "unknown";
  return <><ScreenHeader menuButton={useDrawerButton()} /><div className="page work-page">
    <div className="work-intro"><h1 className="headline">{t.work.headline}</h1>
      <p className="meta" role="status">{progress ?? (unreachable ? t.error.unreachable : ["offline", "wake-timeout"].includes(pcState) ? t.work.wakeHint : t.state[pcState])}</p>
      {(error || failure) && <p className="alert" role="alert">{t.work.sendFailed} {error || failure}</p>}
      {logs && <Disclosure summary={t.work.details}><pre className="mono" data-testid="engine-logs">{logs.join("\n")}</pre><p className="meta">{t.chat.contextHint}</p></Disclosure>}
    </div>
    {data && !target ? <div className="work-first"><p className="meta">{t.work.firstAssistantBody}</p><Button variant="primary" block href="#/settings/assistants/new">{t.work.firstAssistant}</Button></div> : target && <Composer model={target.kind === "model"} disabled={!!progress} target={name} onTarget={() => setPicking(true)} onSend={(text, attachments) => send(text, target, attachments)} />}
    {picking && data && <TargetSheet {...data} current={target} onRefresh={() => void load()} onClose={() => setPicking(false)} onPick={(next) => { localStorage.setItem(computerStorageKey("work:target"), JSON.stringify(next)); setTarget(next); setPicking(false); }} />}
    {conflict && <Sheet title={t.chat.conflictTitle} onClose={() => resolveConflict(false)}><p>{fill(t.chat.conflictBody, { agent: conflict.agentName, model: conflict.modelId ?? "" })}</p><div className="sheet-actions"><Button onClick={() => resolveConflict(false)}>{t.action.cancel}</Button><Button variant="danger" onClick={() => resolveConflict(true)}>{t.chat.conflictConfirm}</Button></div></Sheet>}
  </div></>;
}
