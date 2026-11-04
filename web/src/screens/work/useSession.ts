import { apiUrl } from "../../api/client";
import { useEffect, useReducer, useRef, useState } from "react";
import { api } from "../../api/client";
import { workChanged, type Schemas } from "./data";
import { initialState, reduceSession, type SessionEvent } from "./sessionState";
const EVENT_KINDS = ["prompt", "text", "thought", "tool", "permission", "permission_resolved", "commands", "config", "usage", "done", "failed", "exited"];
/** Stored history has its own cursor; reconnect only with live sequence numbers. */
export function useSession(session: Schemas["AgentSession"]) {
  const [state, dispatch] = useReducer(reduceSession, null, () => initialState(["working", "waiting"].includes(session.state)));
  const [gone, setGone] = useState(false);
  const lastSeq = useRef(0);
  useEffect(() => {
    let stream: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    const connect = () => {
      if (stopped) return;
      stream = new EventSource(apiUrl(`/sessions/${encodeURIComponent(session.id)}/events?after=${lastSeq.current}`));
      for (const kind of EVENT_KINDS) stream.addEventListener(kind, (message) => {
        const event = JSON.parse((message as MessageEvent<string>).data) as SessionEvent;
        lastSeq.current = Math.max(lastSeq.current, event.seq);
        dispatch({ type: "event", event });
        if (["prompt", "permission", "permission_resolved", "done", "failed", "exited"].includes(kind)) workChanged();
        if (kind === "exited") { stopped = true; stream?.close(); }
      });
      stream.onerror = () => {
        stream?.close();
        if (stopped) return;
        api<Schemas["AgentSession"][]>("/sessions").then((sessions) => {
          if (stopped) return;
          if (sessions.some((candidate) => candidate.id === session.id)) timer = setTimeout(connect, 1000);
          else { stopped = true; setGone(true); workChanged(); }
        }, () => { if (!stopped) timer = setTimeout(connect, 1000); });
      };
    };
    connect();
    return () => { stopped = true; stream?.close(); clearTimeout(timer); };
  }, [session.id]);
  return { state, dispatch, gone };
}
