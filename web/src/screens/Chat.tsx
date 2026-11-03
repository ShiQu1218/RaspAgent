import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { usePcReady } from "../app/LiveStatus";
import { useI18n } from "../i18n";

type Engine = components["schemas"]["Engine"];
type Message = components["schemas"]["ChatRequest"]["messages"][number];
interface Saved {
  messages: Message[];
  conversationId?: string;
}

const storageKey = (engineId: string) => `chat:${engineId}`;

function loadSaved(engineId: string): Saved {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey(engineId)) ?? "null") as Saved | null;
    return saved && Array.isArray(saved.messages) ? saved : { messages: [] };
  } catch {
    return { messages: [] };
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

export function Chat() {
  const { t } = useI18n();
  const pcReady = usePcReady();
  const [engines, setEngines] = useState<Engine[]>([]);
  const [engineId, setEngineId] = useState<string | null>(null);
  const [models, setModels] = useState<string[]>([]);
  const [model, setModel] = useState("");
  const [saved, setSaved] = useState<Saved>({ messages: [] });
  const [input, setInput] = useState("");
  const [streaming, setStreaming] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const abort = useRef<AbortController | null>(null);
  const end = useRef<HTMLDivElement>(null);

  const usable = engines.filter((engine) =>
    engine.type === "cli" ? engine.host === "pi" || pcReady : engine.status.state === "ready",
  );
  const engine = usable.find((candidate) => candidate.id === engineId) ?? usable[0];

  useEffect(() => {
    api<Engine[]>("/engines").then(setEngines, () => setFailure(t.error.unreachable));
  }, [t]);

  const selectedId = engine?.id;
  useEffect(() => {
    if (!selectedId) return;
    setSaved(loadSaved(selectedId));
    setModels([]);
    setModel("");
    if (engine.type === "openai-api") {
      api<string[]>(`/engines/${encodeURIComponent(selectedId)}/models`).then(setModels, () => setModels([]));
    }
  }, [selectedId, engine?.type]);

  useEffect(() => {
    end.current?.scrollIntoView?.({ block: "end" });
  }, [saved]);

  useEffect(() => () => abort.current?.abort(), []);

  const update = (id: string, change: (current: Saved) => Saved) =>
    setSaved((current) => {
      const next = change(current);
      localStorage.setItem(storageKey(id), JSON.stringify(next));
      return next;
    });

  const send = async (event: FormEvent) => {
    event.preventDefault();
    const text = input.trim();
    if (!text || !engine || streaming) return;
    const id = engine.id;
    const outgoing: Message[] = [...saved.messages, { role: "user", content: text }];
    update(id, (current) => ({ ...current, messages: [...outgoing, { role: "assistant", content: "" }] }));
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
          ...(saved.conversationId ? { conversationId: saved.conversationId } : {}),
        }),
      });
      if (!response.ok) {
        const body = await response.json().catch(() => null);
        throw new ApiError(body?.error?.code ?? "failed", body?.error?.message ?? response.statusText);
      }
      await readEvents(response, (name, data) => {
        if (name === "delta") {
          update(id, (current) => {
            const messages = current.messages.slice();
            const last = messages[messages.length - 1];
            messages[messages.length - 1] = { ...last, content: last.content + String(data) };
            return { ...current, messages };
          });
        } else if (name === "conversation") {
          update(id, (current) => ({ ...current, conversationId: String(data) }));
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
      update(id, (current) => {
        const last = current.messages[current.messages.length - 1];
        return last?.role === "assistant" && !last.content
          ? { ...current, messages: current.messages.slice(0, -1) }
          : current;
      });
    }
  };

  const clear = () => {
    if (!engine) return;
    localStorage.removeItem(storageKey(engine.id));
    setSaved({ messages: [] });
    setFailure(null);
  };

  if (!engine) {
    return (
      <main className="screen">
        <h1 className="screen-title">{t.chat.title}</h1>
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        <p className="empty">{t.chat.noEngine}</p>
        <a className="button link-button" href="#/engines">
          {t.chat.goEngines}
        </a>
      </main>
    );
  }

  return (
    <main className="screen chat">
      <div className="chat-controls">
        <label>
          <span className="sr-only">{t.chat.engine}</span>
          <select value={engine.id} disabled={streaming} onChange={(e) => setEngineId(e.target.value)}>
            {usable.map((candidate) => (
              <option key={candidate.id} value={candidate.id}>
                {candidate.name}
              </option>
            ))}
          </select>
        </label>
        {models.length > 0 && (
          <label>
            <span className="sr-only">{t.chat.model}</span>
            <select value={model} disabled={streaming} onChange={(e) => setModel(e.target.value)}>
              <option value="">{t.chat.model}</option>
              {models.map((name) => (
                <option key={name}>{name}</option>
              ))}
            </select>
          </label>
        )}
        <button type="button" className="text-button" disabled={streaming} onClick={clear}>
          {t.chat.clear}
        </button>
      </div>
      <div className="messages" aria-live="polite">
        {saved.messages.length === 0 && <p className="empty">{t.chat.empty}</p>}
        {saved.messages.map((message, index) => (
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
    </main>
  );
}
