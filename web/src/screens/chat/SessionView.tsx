import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";
import { AttachmentPicker, type Attachment } from "./AttachmentPicker";
import { CommandList } from "./CommandList";
import { PromptCard } from "./PromptCard";
import { effortValues, isWorking, visibleItems, type ConfigOption } from "./sessionState";
import { ToolLine } from "./ToolLine";
import { useSession } from "./useSession";

type AgentSession = components["schemas"]["AgentSession"];

function OptionSelect({ label, option, onChange }: { label: string; option: ConfigOption; onChange: (value: string) => void }) {
  return (
    <label>
      {label}
      <select aria-label={label} value={option.currentValue} onChange={(e) => onChange(e.target.value)}>
        {option.options.map((choice) => (
          <option key={choice.value} value={choice.value}>
            {choice.name}
          </option>
        ))}
      </select>
    </label>
  );
}

export function SessionView({ session, onNew }: { session: AgentSession; onNew: () => void }) {
  const { t } = useI18n();
  const s = t.session;
  const { state, dispatch, gone, addPrompt, dropPrompt } = useSession(session);
  const [input, setInput] = useState("");
  const [actionFailure, setActionFailure] = useState<string | null>(null);
  const [answering, setAnswering] = useState(false);
  const [effort, setEffort] = useState("");
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [attachmentsBlocked, setAttachmentsBlocked] = useState(false);
  const [pickerKey, setPickerKey] = useState(0);
  const end = useRef<HTMLDivElement>(null);

  const path = `/sessions/${encodeURIComponent(session.id)}`;
  const items = visibleItems(state);
  const working = isWorking(state);
  const ended = state.exited || gone || session.state === "failed" || session.state === "closed";
  const modelOption = state.config.find((option) => option.category === "model");
  const thinkingOption = state.config.find((option) => option.category === "thought_level");
  const efforts = thinkingOption ? [] : effortValues(state.commands);
  const lastItem = items[items.length - 1];

  useEffect(() => {
    end.current?.scrollIntoView?.({ block: "end" });
  }, [items.length, lastItem, state.permissions.length]);

  const report = (error: unknown) => setActionFailure(error instanceof ApiError ? error.message : t.error.unreachable);

  const onAttachments = useCallback((ready: Attachment[], blocked: boolean) => {
    setAttachments(ready);
    setAttachmentsBlocked(blocked);
  }, []);

  const sendText = async (text: string, attached: Attachment[] = []) => {
    setActionFailure(null);
    const prompt = addPrompt(text, attached.map((attachment) => attachment.name));
    try {
      const body = { text, ...(attached.length ? { attachments: attached } : {}) };
      await api(`${path}/prompt`, { method: "POST", body });
    } catch (error) {
      dropPrompt(prompt);
      report(error);
      throw error;
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const text = input.trim();
    if (!text || working || attachmentsBlocked) return;
    setInput("");
    sendText(text, attachments).then(
      () => setPickerKey((key) => key + 1),
      () => setInput(text),
    );
  };

  const setOption = (optionId: string, value: string) => {
    dispatch({ type: "config-value", optionId, value });
    setActionFailure(null);
    api(`${path}/config`, { method: "POST", body: { optionId, value } }).catch(report);
  };

  const answer = async (id: string, optionId: string) => {
    setAnswering(true);
    setActionFailure(null);
    try {
      await api(`${path}/permissions/${encodeURIComponent(id)}`, { method: "POST", body: { optionId } });
      dispatch({ type: "answered", id });
    } catch (error) {
      // Someone else answering first is what the card was waiting for.
      if (error instanceof ApiError && error.code === "already_answered") dispatch({ type: "answered", id });
      else report(error);
    } finally {
      setAnswering(false);
    }
  };

  const sendEffort = (value: string) => {
    setEffort(value);
    if (value) sendText(`/effort ${value}`).catch(() => setEffort(""));
  };

  return (
    <>
      <div className="session-head" data-testid="session-header">
        <span className="session-name">
          <strong>{session.agentName}</strong>
          {session.modelId && <span className="muted"> · {session.modelId}</span>}
        </span>
        <button type="button" className="text-button" onClick={onNew}>
          {s.new}
        </button>
      </div>
      {!ended && (modelOption || thinkingOption || efforts.length > 0) && (
        <div className="chat-controls">
          {modelOption && (
            <OptionSelect label={t.chat.model} option={modelOption} onChange={(value) => setOption(modelOption.id, value)} />
          )}
          {thinkingOption && (
            <OptionSelect label={t.chat.thinking} option={thinkingOption} onChange={(value) => setOption(thinkingOption.id, value)} />
          )}
          {efforts.length > 0 && (
            <label>
              {t.chat.thinking}
              <select aria-label={t.chat.thinking} value={effort} disabled={working} onChange={(e) => sendEffort(e.target.value)}>
                <option value="">{t.chat.defaultChoice}</option>
                {efforts.map((value) => (
                  <option key={value}>{value}</option>
                ))}
              </select>
            </label>
          )}
        </div>
      )}
      <div className="messages" aria-live="polite">
        {items.length === 0 && !ended && <p className="empty">{t.chat.empty}</p>}
        {items.map((item, index) => {
          if (item.type === "tool") return <ToolLine key={item.id} title={item.title} status={item.status} />;
          if (item.type === "thought") {
            return (
              <details key={index} className="thought">
                <summary>{s.thought}</summary>
                <p>{item.text}</p>
              </details>
            );
          }
          return (
            <p key={index} className={`message ${item.type}`} data-testid={`message-${item.type}`}>
              {item.text}
              {item.type === "user" && item.attachments && <span className="message-attachments">{item.attachments.join(", ")}</span>}
            </p>
          );
        })}
        {state.permissions.map((permission) => (
          <PromptCard
            key={permission.id}
            title={permission.title}
            parameters={permission.parameters}
            choices={permission.options.map((option) => ({ id: option.optionId, name: option.name, kind: option.kind }))}
            disabled={answering}
            onChoose={(optionId) => void answer(permission.id, optionId)}
          />
        ))}
        {(state.failure !== null || ended) && (
          <p role="alert" className="alert">
            {state.failure || s.ended}
          </p>
        )}
        {actionFailure && !ended && state.failure === null && (
          <p role="alert" className="alert">
            {actionFailure}
          </p>
        )}
        {state.output && (
          <pre className="logs" data-testid="session-output">
            {state.output}
          </pre>
        )}
        <div ref={end} />
      </div>
      {!ended && (
        <div className="composer-area">
          <CommandList commands={state.commands} input={input} onPick={(name) => setInput(`/${name} `)} />
          <AttachmentPicker key={pickerKey} sessionId={session.id} onChange={onAttachments} />
          <form className="composer" onSubmit={submit}>
            <label className="composer-field">
              <span className="sr-only">{t.chat.message}</span>
              <textarea rows={2} value={input} onChange={(e) => setInput(e.target.value)} />
            </label>
            {working ? (
              <button type="button" className="button" onClick={() => void api(`${path}/cancel`, { method: "POST" }).catch(report)}>
                {t.chat.stop}
              </button>
            ) : (
              <button type="submit" className="button primary" disabled={!input.trim() || attachmentsBlocked}>
                {t.chat.send}
              </button>
            )}
          </form>
        </div>
      )}
    </>
  );
}
