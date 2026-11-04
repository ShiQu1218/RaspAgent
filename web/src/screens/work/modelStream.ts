import { apiUrl } from "../../api/client";
import { useCallback, useSyncExternalStore } from "react";
import { ApiError } from "../../api/client";
import { workChanged, type Schemas } from "./data";
import { initialState, reduceSession, type SessionState } from "./sessionState";

type Run = { state: SessionState; controller?: AbortController; model?: string; reasoning?: string };
const runs = new Map<string, Run>();
const listeners = new Map<() => void, string>();
const notify = () => listeners.forEach((_, listener) => listener());
const forgetIdle = (id: string) => { if (!runs.get(id)?.controller && ![...listeners.values()].includes(id)) runs.delete(id); };
const subscribe = (id: string, listener: () => void) => {
  listeners.set(listener, id);
  return () => { listeners.delete(listener); queueMicrotask(() => forgetIdle(id)); };
};
export function useModelStream(id: string) { return useSyncExternalStore(useCallback((listener) => subscribe(id, listener), [id]), () => runs.get(id)); }
export function seedModel(id: string, state: SessionState) { if (!runs.has(id)) { runs.set(id, { state }); notify(); } }
export function stopModel(id: string) { runs.get(id)?.controller?.abort(); }

/** Keep the POST stream alive when navigating between tasks. No transcript is saved in browser storage. */
export async function sendModel(input: Schemas["ChatRequest"], onWork: (id: string) => void) {
  const controller = new AbortController();
  const previousState = input.workId ? runs.get(input.workId)?.state : undefined;
  let id = input.workId;
  let run: Run | undefined;
  const event = (kind: string, data: unknown) => {
    if (!run || !id) return;
    run = { ...run, state: reduceSession(run.state, { type: "event", event: { seq: run.state.lastSeq + 1, kind, data } }) };
    runs.set(id, run); notify();
  };
  const response = await fetch(apiUrl("/chat"), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(input), signal: controller.signal });
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw new ApiError(body?.error?.code ?? "failed", body?.error?.message ?? response.statusText);
  }
  if (!response.body) throw new Error("missing_stream");
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  let finished = false;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += value;
      let match: RegExpExecArray | null;
      while ((match = /\r?\n\r?\n/.exec(buffer))) {
        const block = buffer.slice(0, match.index);
        buffer = buffer.slice(match.index + match[0].length);
        const name = /^event: ?(.*)$/m.exec(block)?.[1]?.trim();
        const raw = block.split(/\r?\n/).filter((line) => line.startsWith("data:")).map((line) => line.slice(5).trimStart()).join("\n");
        if (!name || !raw) continue;
        const data: unknown = JSON.parse(raw);
        if (name === "work") {
          id = (data as { id: string }).id;
          run = { state: runs.get(id)?.state ?? previousState ?? initialState(), controller, model: input.model, reasoning: input.reasoning };
          event("prompt", { text: input.messages.at(-1)?.content ?? "" });
          onWork(id); workChanged();
        } else if (name === "delta") event("text", { content: { text: String(data) } });
        else if (name === "error") {
          const message = (data as { message: string }).message;
          event("failed", { error: message });
          throw new Error(message);
        } else if (name === "done") { finished = true; event("done", null); }
      }
    }
    if (!id) throw new Error("missing_work_id");
    if (!finished) throw new Error("stream_interrupted");
  } catch (error) {
    event("failed", { error: error instanceof Error ? error.message : String(error) });
    throw error;
  } finally {
    event("done", null);
    if (run && id) {
      runs.set(id, { ...run, controller: undefined }); notify();
      // Give the first task navigation time to subscribe before dropping a completed response.
      const finishedId = id;
      setTimeout(() => forgetIdle(finishedId), 60_000);
    }
    reader.releaseLock(); workChanged();
  }
}
