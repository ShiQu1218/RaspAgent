import { computerStorageKey } from "../../api/client";
import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "../../api/client";
import { useRoute } from "../../app/routes";
import { useDrawerButton } from "../../app/Shell";
import { useI18n } from "../../i18n";
import { Button, Disclosure, Field, Menu, ScreenHeader } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { ApprovalCard } from "./ApprovalCard";
import { Composer } from "./Composer";
import { findWork, hasEnded, loadHistory, workChanged, type Schemas, type Work } from "./data";
import { Message } from "./Message";
import { sendModel, seedModel, stopModel, useModelStream } from "./modelStream";
import { effortValues, initialState, type ConfigOption, type SessionState } from "./sessionState";
import { ToolSteps } from "./ToolSteps";
import { rememberOptions, targetLabel, thinkingName } from "./assistantModels";
import { ModelChoices, ThinkingChoices } from "./ModelChoices";
import { PermissionControl } from "./PermissionControl";
import { startedSessions, useSendTask } from "./useSendTask";
import { useSession } from "./useSession";
import "./work.css";

export function Conversation() {
  const id = useRoute().params[0] ?? "";
  return <LoadConversation key={id} id={id} />;
}

function LoadConversation({ id }: { id: string }) {
  const { t } = useI18n();
  const menuButton = useDrawerButton();
  const [work, setWork] = useState<Work | null>(null);
  const [failure, setFailure] = useState(false);
  useEffect(() => {
    let current = true;
    const refresh = () => findWork(id).then((next) => {
      if (current) { setWork(next); setFailure(false); if (hasEnded(next)) clearInterval(timer); }
    }, () => { if (current) setFailure(true); });
    void refresh();
    const timer = setInterval(() => void refresh(), 5000);
    window.addEventListener("work-changed", refresh);
    return () => { current = false; clearInterval(timer); window.removeEventListener("work-changed", refresh); };
  }, [id]);
  if (work) return hasEnded(work) ? <HistoryConversation key={`ended:${id}`} work={work} /> : work.kind === "assistant" ? <AssistantConversation work={work} /> : <ModelConversation work={work} />;
  const session = startedSessions.get(id);
  if (session) return <AssistantConversation work={{ ...session, state: session.state === "loading-model" ? "starting" : session.state, kind: "assistant", modelId: session.modelId ?? "", title: "", updatedAt: session.createdAt, endedAt: null }} />;
  return <><ScreenHeader menuButton={menuButton} title={t.shell.newTask} /><div className="page">{failure && <p className="alert" role="alert">{t.work.loadFailed}</p>}</div></>;
}

function HistoryConversation({ work }: { work: Work }) {
  const { t } = useI18n();
  const [state, setState] = useState(initialState());
  const [error, setError] = useState<string | null>(null);
  useEffect(() => { let current = true; loadHistory(work.id).then((next) => { if (current) setState({ ...next, permissions: [] }); }, () => { if (current) setError(t.work.loadFailed); }); return () => { current = false; }; }, [work.id, t]);
  return <ConversationView work={work} state={state} ended error={error} />;
}

function AssistantConversation({ work }: { work: Work }) {
  const { t } = useI18n();
  const { state, dispatch, gone } = useSession({ id: work.id, agentId: work.agentId, agentName: work.agentName, modelId: work.modelId, state: work.state === "ended" ? "closed" : work.state, createdAt: work.createdAt });
  const sender = useSendTask();
  const [failure, setFailure] = useState<string | null>(null);
  const [answering, setAnswering] = useState(false);
  const path = `/sessions/${encodeURIComponent(work.id)}`;
  // A session on a local model reports that model's list, not the assistant's own.
  useEffect(() => { if (!work.modelId) rememberOptions(work.agentId, state.config); }, [work.agentId, work.modelId, state.config]);
  const report = (error: unknown) => setFailure(error instanceof Error ? error.message : t.error.unreachable);
  const setOption = async (optionId: string, value: string) => {
    setFailure(null);
    try { await api(`${path}/config`, { method: "POST", body: { optionId, value } }); dispatch({ type: "config-value", optionId, value }); } catch (error) { report(error); }
  };
  const answer = async (id: string, optionId: string) => {
    setAnswering(true); setFailure(null);
    try { await api(`${path}/permissions/${encodeURIComponent(id)}`, { method: "POST", body: { optionId } }); dispatch({ type: "answered", id }); workChanged(); }
    catch (error) { if (error instanceof ApiError && error.code === "already_answered") dispatch({ type: "answered", id }); else report(error); }
    finally { setAnswering(false); }
  };
  if (gone) return <HistoryConversation work={{ ...work, state: "ended" }} />;
  return <ConversationView work={work} state={state} ended={state.exited} error={failure || sender.error} progress={sender.progress} answering={answering} onAnswer={(id, option) => void answer(id, option)}
    onOption={(id, value) => void setOption(id, value)} onEffort={(value) => void api(`${path}/prompt`, { method: "POST", body: { text: `/effort ${value}` } }).catch(report)}
    onSend={(text, attachments) => sender.send(text, { kind: "assistant", id: work.agentId }, attachments, work.id)}
    onStop={() => void api(`${path}/cancel`, { method: "POST" }).catch(report)}
    onEnd={async () => { await api(path, { method: "DELETE" }); startedSessions.delete(work.id); workChanged(); }} />;
}

function ModelConversation({ work }: { work: Work }) {
  const { t } = useI18n();
  const run = useModelStream(work.id);
  const [error, setError] = useState<string | null>(null);
  const [models, setModels] = useState<Schemas["LocalModel"][]>([]);
  const [model, setModel] = useState(run?.model ?? work.modelId);
  const [reasoning, setReasoning] = useState(run?.reasoning ?? "");
  useEffect(() => { void api<Schemas["LocalModel"][]>("/models").then(setModels, () => undefined); }, []);
  useEffect(() => {
    if (run || work.state === "working") return;
    // shortcut: POST streams cannot resume after reload; use live replay when the API provides it.
    let current = true;
    loadHistory(work.id).then((state) => { if (current) seedModel(work.id, state); }, () => { if (current) setError(t.work.loadFailed); });
    return () => { current = false; };
  }, [run, work.id, work.state, t]);
  const state = run?.state ?? initialState(work.state === "working");
  const offered = models.filter((candidate) => candidate.engineId === work.agentId);
  const thinking = offered.find((candidate) => candidate.id === model)?.reasoningOptions ?? [];
  const options: ConfigOption[] = offered.length ? [{ id: "model", name: t.chat.model, category: "model", currentValue: model, options: [{ value: "", name: t.chat.defaultChoice }, ...offered.map((item) => ({ value: item.id, name: item.id }))] }] : [];
  if (thinking.length) options.push({ id: "reasoning", name: t.chat.thinking, category: "thought_level", currentValue: reasoning, options: [{ value: "", name: t.chat.defaultChoice }, ...thinking.map((value) => ({ value, name: value }))] });
  return <ConversationView work={work} state={{ ...state, config: options }} error={error} ended={false} progress={!run && work.state === "working" ? t.work.waitingForReply : null}
    onOption={(id, value) => { if (id === "model") { setModel(value); setReasoning(""); } else setReasoning(value); }}
    onSend={run ? async (text) => {
      setError(null);
      const messages: Schemas["ChatRequest"]["messages"] = state.timeline.flatMap((item) => item.type === "user" || item.type === "assistant" ? [{ role: item.type, content: item.text }] : []);
      const sameModel = model === work.modelId;
      try { await sendModel({ ...(sameModel ? { workId: work.id } : {}), engineId: work.agentId, messages: [...messages, { role: "user", content: text }], ...(model ? { model } : {}), ...(reasoning ? { reasoning } : {}) }, (id) => { if (!sameModel) location.hash = `#/work/${encodeURIComponent(id)}`; }); }
      catch (error) { setError(error instanceof Error ? error.message : t.error.unreachable); throw error; }
    } : undefined} onStop={() => stopModel(work.id)}
    onEnd={async () => { await api(`/work/${encodeURIComponent(work.id)}/end`, { method: "POST" }); stopModel(work.id); workChanged(); }} />;
}

function ConversationView({ work, state, ended, error, progress, answering, onAnswer, onOption, onEffort, onSend, onStop, onEnd }: {
  work: Work; state: SessionState; ended: boolean; error?: string | null; progress?: string | null; answering?: boolean;
  onAnswer?: (id: string, option: string) => void; onOption?: (id: string, value: string) => void; onEffort?: (value: string) => void;
  onSend?: (text: string, attachments: Schemas["Attachment"][]) => Promise<void>; onStop?: () => void; onEnd?: () => Promise<void>;
}) {
  const { t } = useI18n();
  const [settings, setSettings] = useState(false);
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [ending, setEnding] = useState(false);
  const [following, setFollowing] = useState(true);
  const [hubApprovals, setHubApprovals] = useState<Schemas["Approval"][]>([]);
  const [hubDeciding, setHubDeciding] = useState(false);
  const bottom = useRef<HTMLDivElement>(null);
  const followingRef = useRef(true);
  useEffect(() => {
    if (ended || work.kind !== "assistant") { setHubApprovals([]); return; }
    let active = true;
    const pollApprovals = () => void api<Schemas["Approval"][]>("/approvals").then((list) => { if (active) setHubApprovals(list); }, () => {});
    pollApprovals();
    const timer = setInterval(pollApprovals, 2000);
    return () => { active = false; clearInterval(timer); };
  }, [ended, work.kind]);
  const decideHubApproval = async (approvalId: string, allow: boolean) => {
    setHubDeciding(true);
    try {
      await api(`/approvals/${encodeURIComponent(approvalId)}/decision`, { method: "POST", body: { allow } });
      setHubApprovals((cur) => cur.filter((a) => a.id !== approvalId));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t.error.unreachable);
    } finally {
      setHubDeciding(false);
    }
  };
  useEffect(() => {
    const container = document.querySelector(".app-main");
    const onScroll = () => { if (container) { followingRef.current = container.scrollHeight - container.scrollTop - container.clientHeight < 80; setFollowing(followingRef.current); } };
    container?.addEventListener("scroll", onScroll);
    return () => container?.removeEventListener("scroll", onScroll);
  }, []);
  useEffect(() => { if (followingRef.current) bottom.current?.scrollIntoView({ block: "end" }); }, [state.timeline, state.permissions]);
  const title = work.title || state.timeline.find((item) => item.type === "user")?.text.split("\n")[0] || work.agentName;
  const efforts = state.config.some((option) => option.category === "thought_level") ? [] : effortValues(state.commands);
  const options = state.config.filter((option) => ["model", "thought_level"].includes(option.category ?? ""));
  const picked = (category: string) => { const option = options.find((item) => item.category === category); return option?.options.find((choice) => choice.value === option.currentValue && choice.value && choice.value !== "default"); };
  const pickedThinking = picked("thought_level");
  const target = targetLabel(work.agentName, picked("model")?.name, pickedThinking && thinkingName(t, pickedThinking.value, pickedThinking.name));
  const permissionOption = state.config.find((option) => option.category === "mode" && option.options?.length);
  const openOptions = options.length || efforts.length ? () => setSettings(true) : undefined;
  const startSame = () => { localStorage.setItem(computerStorageKey("work:target"), JSON.stringify({ kind: work.kind, id: work.agentId })); location.hash = "#/"; };
  return <><ScreenHeader menuButton={useDrawerButton()} title={title} testId="session-header" subtitle={`${work.agentName}${work.modelId ? ` · ${work.modelId}` : ""} · ${t.pc}`} actions={!ended && <Menu label={t.work.actions} items={[
    ...(openOptions ? [{ label: t.work.options, onSelect: openOptions }] : []),
    { label: t.work.endTask, danger: true, onSelect: () => setConfirmEnd(true) },
  ]} />} /><div className="page work-page">
        <div className="work-messages" aria-live="polite">{state.timeline.map((item, index, items) => {
      if (item.type === "tool") {
        if (items[index - 1]?.type === "tool") return null;
        const group = [];
        for (let next = index; next < items.length && items[next].type === "tool"; next++) group.push(items[next] as Extract<typeof item, { type: "tool" }>);
        return <ToolSteps key={index} items={group} />;
      }
      if (item.type === "thought") return <Disclosure key={index} summary={t.session.thought}><p className="meta">{item.text}</p></Disclosure>;
      return <Message key={index} {...item} />;
    })}
      {!ended && state.permissions.map((permission) => <ApprovalCard key={permission.id} title={permission.title} parameters={permission.parameters} choices={permission.options.map((option) => ({ id: option.optionId, name: option.name, kind: option.kind }))} disabled={answering} onChoose={(choice) => onAnswer?.(permission.id, choice)} />)}
      {!ended && hubApprovals.map((approval) => <ApprovalCard key={`hub:${approval.id}`} title={`${approval.clientName}: ${approval.operation} (${approval.target})`} parameters={approval.params} choices={[{ id: "allow", name: t.approvals.allow, kind: "allow_once" }, { id: "deny", name: t.approvals.deny, kind: "reject_once" }]} disabled={hubDeciding} onChoose={(choice) => void decideHubApproval(approval.id, choice === "allow")} />)}
      {(error || state.failure || actionError) && <p className="alert" role="alert">{t.work.sendFailed} {error || state.failure || actionError}</p>}
      {state.output && <Disclosure summary={t.work.details}><pre className="mono" data-testid="session-output">{state.output}</pre></Disclosure>}
      {!onSend && progress && <p className="meta" role="status">{progress}</p>}
      {!following && <button className="jump-latest" onClick={() => { followingRef.current = true; setFollowing(true); bottom.current?.scrollIntoView({ block: "end" }); }}>{t.work.jumpLatest}</button>}
    </div>
    {ended ? <div className="work-first"><p className="meta">{t.session.ended}</p><Button block onClick={startSame}>{t.work.startSame}</Button></div> : onSend && <Composer sessionId={work.id} model={work.kind === "model"} target={target} onTarget={openOptions} permission={permissionOption && <PermissionControl option={permissionOption} value={permissionOption.currentValue} onPick={(value) => onOption?.(permissionOption.id, value)} />} working={state.busy} disabled={!!progress} commands={state.commands} onSend={onSend} onStop={onStop}>{progress && <p className="meta" role="status">{progress}</p>}</Composer>}
    <div ref={bottom} />
    {settings && <Sheet title={t.work.options} onClose={() => setSettings(false)}>{options.map((option) => option.category === "model"
        ? <div key={option.id}><ModelChoices option={option} value={option.currentValue} disabled={work.kind === "model" && state.busy} onPick={(value) => { onOption?.(option.id, value); setSettings(false); }} />{work.kind === "model" && <p className="meta">{t.work.modelChangeHint}</p>}</div>
        : <ThinkingChoices key={option.id} option={option} value={option.currentValue} disabled={work.kind === "model" && state.busy} onPick={(value) => onOption?.(option.id, value)} />)}
      {efforts.length > 0 && <Field label={t.chat.thinking}><select className="input" aria-label={t.chat.thinking} defaultValue="" disabled={state.busy} onChange={(event) => onEffort?.(event.target.value)}><option value="">{t.chat.defaultChoice}</option>{efforts.map((value) => <option key={value}>{value}</option>)}</select></Field>}<Button onClick={() => setSettings(false)}>{t.work.done}</Button></Sheet>}
    {confirmEnd && <Sheet title={t.work.endConfirm} onClose={() => setConfirmEnd(false)}><p>{t.work.endBody}</p><div className="sheet-actions"><Button disabled={ending} onClick={() => setConfirmEnd(false)}>{t.action.cancel}</Button><Button variant="danger" disabled={ending} onClick={() => { setEnding(true); void onEnd?.().then(() => setConfirmEnd(false), (error: unknown) => { setActionError(error instanceof Error ? error.message : t.error.unreachable); setConfirmEnd(false); }).finally(() => setEnding(false)); }}>{t.work.endTask}</Button></div></Sheet>}
  </div></>;
}
