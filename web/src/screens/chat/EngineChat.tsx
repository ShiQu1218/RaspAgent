import { useEffect, useRef, useState, type FormEvent } from "react";
import { ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";

type Schemas = components["schemas"];
type Message = Schemas["ChatRequest"]["messages"][number];

const storageKey = (engineId: string) => `chat:${engineId}`;

function loadSaved(engineId: string): Message[] {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey(engineId)) ?? "null") as { messages?: Message[] } | null;
    return Array.isArray(saved?.messages) ? saved.messages : [];
  } catch {
    return [];
  }
}

/** Reads a server-sent event stream from a POST response, which EventSource cannot do. */
async function readEvents(response: Response, onEvent: (name: string, data: unknown) => void) {
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) return;
    buffer += value;
    const blocks = buffer.split("\n\n");
    buffer = blocks.pop() ?? "";
    for (const block of blocks) {
      const name = /^event: (.*)$/m.exec(block)?.[1];
      const data = /^data: (.*)$/m.exec(block)?.[1];
      if (name && data !== undefined) onEvent(name, JSON.parse(data));
    }
  }
}

interface Props {
  engine: Schemas["Engine"];
  models: Schemas["LocalModel"][];
  onBack: () => void;
}

/** Plain chat with a running engine, with no agent involved. */
export function EngineChat({ engine, models, onBack }: Props) {
  const { t } = useI18n();
  const id = engine.id;
  const [messages, setMessages] = useState<Message[]>(() => loadSaved(id));
  const [model, setModel] = useState("");
  const [reasoning, setReasoning] = useState("");
  const [input, setInput] = useState("");
  const [streaming, setStreaming] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const abort = useRef<AbortController | null>(null);
  const end = useRef<HTMLDivElement>(null);

  const offered = models.filter((candidate) => candidate.engineId === id);
  const reasoningOptions = offered.find((candidate) => candidate.id === model)?.reasoningOptions ?? [];

  useEffect(() => {
    end.current?.scrollIntoView?.({ block: "end" });
  }, [messages]);
  useEffect(() => () => abort.current?.abort(), []);

  const update = (change: (current: Message[]) => Message[]) =>
    setMessages((current) => {
      const next = change(current);
      localStorage.setItem(storageKey(id), JSON.stringify({ messages: next }));
      return next;
    });

  const send = async (event: FormEvent) => {
    event.preventDefault();
    const text = input.trim();
    if (!text || streaming) return;
    const outgoing: Message[] = [...messages, { role: "user", content: text }];
    update(() => [...outgoing, { role: "assistant", content: "" }]);
    setInput("");
    setFailure(null);
    setStreaming(true);
    const controller = new AbortController();
    abort.current = controller;
    try {
      const response = await fetch("/api/v1/chat", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        signal: controller.signal,
        body: JSON.stringify({
          engineId: id,
          messages: outgoing,
          ...(model ? { model } : {}),
          ...(reasoning ? { reasoning } : {}),
        }),
      });
      if (!response.ok) {
        const body = await response.json().catch(() => null);
        throw new ApiError(body?.error?.code ?? "failed", body?.error?.message ?? response.statusText);
      }
      await readEvents(response, (name, data) => {
        if (name === "delta") {
          update((current) => {
            const last = current[current.length - 1];
            return [...current.slice(0, -1), { ...last, content: last.content + String(data) }];
          });
        } else if (name === "error") {
          setFailure((data as { message: string }).message);
        }
      });
    } catch (error) {
      if ((error as Error).name === "AbortError") setFailure(t.chat.stopped);
      else setFailure(error instanceof Error ? error.message : t.error.unreachable);
    } finally {
      setStreaming(false);
      abort.current = null;
      // An answer that never started must not stay as an empty bubble.
      update((current) => {
        const last = current[current.length - 1];
        return last?.role === "assistant" && !last.content ? current.slice(0, -1) : current;
      });
    }
  };

  const clear = () => {
    localStorage.removeItem(storageKey(id));
    setMessages([]);
    setFailure(null);
  };

  return (
    <>
      <div className="session-head">
        <strong className="session-name">{engine.name}</strong>
        <button type="button" className="text-button" disabled={streaming} onClick={clear}>
          {t.chat.clear}
        </button>
        <button type="button" className="text-button" disabled={streaming} onClick={onBack}>
          {t.chat.back}
        </button>
      </div>
      {offered.length > 0 && (
        <div className="chat-controls">
          <label>
            {t.chat.model}
            <select
              aria-label={t.chat.model}
              value={model}
              disabled={streaming}
              onChange={(e) => {
                setModel(e.target.value);
                setReasoning("");
              }}
            >
              <option value="">{t.chat.defaultChoice}</option>
              {offered.map((candidate) => (
                <option key={candidate.id}>{candidate.id}</option>
              ))}
            </select>
          </label>
          {reasoningOptions.length > 0 && (
            <label>
              {t.chat.thinking}
              <select aria-label={t.chat.thinking} value={reasoning} disabled={streaming} onChange={(e) => setReasoning(e.target.value)}>
                <option value="">{t.chat.defaultChoice}</option>
                {reasoningOptions.map((option) => (
                  <option key={option}>{option}</option>
                ))}
              </select>
            </label>
          )}
        </div>
      )}
      <div className="messages" aria-live="polite">
        {messages.length === 0 && <p className="empty">{t.chat.empty}</p>}
        {messages.map((message, index) => (
          <p key={index} className={`message ${message.role}`} data-testid={`message-${message.role}`}>
            {message.content}
          </p>
        ))}
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        <div ref={end} />
      </div>
      <form className="composer" onSubmit={(event) => void send(event)}>
        <label className="composer-field">
          <span className="sr-only">{t.chat.message}</span>
          <textarea rows={2} value={input} onChange={(e) => setInput(e.target.value)} />
        </label>
        {streaming ? (
          <button type="button" className="button" onClick={() => abort.current?.abort()}>
            {t.chat.stop}
          </button>
        ) : (
          <button type="submit" className="button primary" disabled={!input.trim()}>
            {t.chat.send}
          </button>
        )}
      </form>
    </>
  );
}
