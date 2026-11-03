import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { api } from "../../api/client";
import type { components } from "../../api/schema";
import { initialState, reduceSession, type SessionEvent, type StoredPrompt } from "./sessionState";

type AgentSession = components["schemas"]["AgentSession"];

const RECONNECT_MS = 1000;
const EVENT_KINDS = [
  "text",
  "thought",
  "tool",
  "permission",
  "permission_resolved",
  "commands",
  "config",
  "usage",
  "done",
  "failed",
  "exited",
];
const promptsKey = (id: string) => `chat:prompts:${id}`;

function loadPrompts(id: string): StoredPrompt[] {
  try {
    const saved = JSON.parse(localStorage.getItem(promptsKey(id)) ?? "[]") as StoredPrompt[];
    return Array.isArray(saved) ? saved : [];
  } catch {
    return [];
  }
}

export function forgetPrompts(id: string) {
  localStorage.removeItem(promptsKey(id));
}

/** Follows a session's events, reconnecting from the last one so phones can sleep and return. */
export function useSession(session: AgentSession) {
  const id = session.id;
  const [state, dispatch] = useReducer(reduceSession, null, () =>
    initialState(loadPrompts(id), session.state === "working" || session.state === "waiting"),
  );
  const [gone, setGone] = useState(false);
  const lastSeq = useRef(0);

  useEffect(() => {
    let stream: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;

    const connect = () => {
      if (stopped) return;
      const onEvent = (message: Event) => {
        const event = JSON.parse((message as MessageEvent<string>).data) as SessionEvent;
        lastSeq.current = Math.max(lastSeq.current, event.seq);
        dispatch({ type: "event", event });
        if (event.kind === "exited") {
          stopped = true;
          stream?.close();
        }
      };
      stream = new EventSource(`/api/v1/sessions/${encodeURIComponent(id)}/events?after=${lastSeq.current}`);
      for (const kind of EVENT_KINDS) stream.addEventListener(kind, onEvent);
      stream.onerror = () => {
        stream?.close();
        if (stopped) return;
        // The Hub forgets sessions when it restarts, so a failed stream may have nothing to return to.
        api<AgentSession[]>("/sessions").then(
          (sessions) => {
            if (sessions.some((candidate) => candidate.id === id)) timer = setTimeout(connect, RECONNECT_MS);
            else setGone(true);
          },
          () => {
            timer = setTimeout(connect, RECONNECT_MS);
          },
        );
      };
    };
    connect();
    return () => {
      stopped = true;
      stream?.close();
      clearTimeout(timer);
    };
  }, [id]);

  const addPrompt = useCallback(
    (text: string, attachments: string[] = []) => {
      const prompt: StoredPrompt = { text, afterSeq: lastSeq.current, ...(attachments.length ? { attachments } : {}) };
      localStorage.setItem(promptsKey(id), JSON.stringify([...loadPrompts(id), prompt]));
      dispatch({ type: "prompt", prompt });
      return prompt;
    },
    [id],
  );

  const dropPrompt = useCallback(
    (prompt: StoredPrompt) => {
      const remaining = loadPrompts(id).filter(
        (saved) => saved.text !== prompt.text || saved.afterSeq !== prompt.afterSeq,
      );
      localStorage.setItem(promptsKey(id), JSON.stringify(remaining));
      dispatch({ type: "drop-prompt", prompt });
    },
    [id],
  );

  return { state, dispatch, gone, addPrompt, dropPrompt };
}
