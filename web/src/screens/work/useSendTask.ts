import { useEffect, useRef, useState } from "react";
import { api, ApiError, type Status } from "../../api/client";
import { fill, useI18n } from "../../i18n";
import { uploadAttachment, type Attachment } from "./AttachmentPicker";
import { forgetOptions } from "./assistantModels";
import { sendModel } from "./modelStream";
import { workChanged, type Schemas, type Target } from "./data";

export const startedSessions = new Map<string, Schemas["AgentSession"]>();
export function useSendTask() {
  const { t } = useI18n();
  const [progress, setProgress] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [logs, setLogs] = useState<string[] | null>(null);
  const [conflict, setConflict] = useState<Schemas["AgentSession"] | null>(null);
  const decision = useRef<((answer: boolean) => void) | null>(null);
  const pendingSession = useRef<{ target: string; session: Schemas["AgentSession"] } | null>(null);
  // A wake can take minutes; a prompt must not go out after the person has left this screen.
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; decision.current?.(false); decision.current = null; };
  }, []);
  const resolveConflict = (answer: boolean) => { decision.current?.(answer); decision.current = null; setConflict(null); };
  const checkMounted = () => { if (!mounted.current) throw new Error(t.work.cancelled); };
  const retryOffline = async <T,>(action: () => Promise<T>): Promise<T> => {
    checkMounted();
    try { return await action(); } catch (error) {
      if (!(error instanceof ApiError) || error.code !== "pc_offline") throw error;
      checkMounted();
      setProgress(t.chat.wakingPc);
      await api("/power/wake", { method: "POST" });
      const deadline = Date.now() + 180_000;
      while (mounted.current && Date.now() < deadline) {
        const status = await api<Status>("/status");
        checkMounted();
        if (status.pc.state === "online-ready") return action();
        if (["wake-timeout", "incompatible", "unpaired"].includes(status.pc.state)) throw new Error(t.work.wakeFailed);
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      throw new Error(mounted.current ? t.work.wakeFailed : t.work.cancelled);
    }
  };
  const send = async (text: string, target: Target, attachments: Attachment[], sessionId?: string) => {
    setError(null); setLogs(null); setProgress(t.work.sending);
    try {
      if (target.kind === "model") {
        setProgress(t.work.startingModel);
        await retryOffline(() => sendModel({ engineId: target.id, messages: [{ role: "user", content: text }], ...(target.model ? { model: target.model.id } : {}), ...(target.reasoning ? { reasoning: target.reasoning } : {}) }, (id) => { if (mounted.current) location.hash = `#/work/${encodeURIComponent(id)}`; }));
      } else {
        let id = sessionId;
        if (!id) {
          const key = JSON.stringify(target);
          let session = pendingSession.current?.target === key ? pendingSession.current.session : undefined;
          if (!session) {
            const create = () => api<Schemas["AgentSession"]>("/sessions", { method: "POST", body: { agentId: target.id, ...(target.model ? { localModel: target.model } : {}) } });
            setProgress(target.model ? fill(t.chat.loadingModel, { model: target.model.id }) : t.work.starting);
            try { session = await retryOffline(create); } catch (error) {
              if (!(error instanceof ApiError) || error.code !== "session_conflict") throw error;
              const sessions = await api<Schemas["AgentSession"][]>("/sessions");
              checkMounted();
              const holder = sessions.find((item) => item.modelId) ?? sessions[0];
              if (!holder) throw error;
              setConflict(holder);
              if (!await new Promise<boolean>((resolve) => { decision.current = resolve; })) throw new Error(t.work.cancelled);
              checkMounted();
              await api(`/sessions/${encodeURIComponent(holder.id)}`, { method: "DELETE" }); workChanged();
              session = await retryOffline(create);
            }
            // Model first: switching models resets the thinking level.
            for (const setting of [target.assistantModel, target.assistantThinking, target.assistantPermission]) {
              checkMounted();
              if (!setting) continue;
              const { optionId, value, name } = setting;
              // Never answer on a setting the person did not choose: stop here and let them pick again.
              try { await api(`/sessions/${encodeURIComponent(session.id)}/config`, { method: "POST", body: { optionId, value } }); } catch {
                forgetOptions(target.id);
                await api(`/sessions/${encodeURIComponent(session.id)}`, { method: "DELETE" }).catch(() => undefined);
                workChanged();
                throw new Error(fill(t.chat.settingFailed, { setting: name }));
              }
            }
            pendingSession.current = { target: key, session };
            startedSessions.set(session.id, session); workChanged();
          }
          id = session.id;
        }
        checkMounted();
        const uploaded = await Promise.all(attachments.map((item) => item.file ? uploadAttachment(id!, item.name, item.file) : item));
        checkMounted();
        setProgress(t.work.sending);
        await retryOffline(() => api(`/sessions/${encodeURIComponent(id!)}/prompt`, { method: "POST", body: { text, ...(uploaded.length ? { attachments: uploaded } : {}) } }));
        pendingSession.current = null;
        workChanged(); if (mounted.current) location.hash = `#/work/${encodeURIComponent(id)}`;
      }
    } catch (error) {
      setError(error instanceof Error ? error.message : t.error.unreachable);
      const engineId = target.kind === "model" ? target.id : target.model?.engineId;
      if (engineId) setLogs(await api<string[]>(`/engines/${encodeURIComponent(engineId)}/logs`).catch(() => null));
      throw error;
    } finally { setProgress(null); }
  };
  return { send, progress, error, logs, conflict, resolveConflict };
}
