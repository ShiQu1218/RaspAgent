import { apiUrl } from "../api/client";
import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { api, type PcStatus, type Status } from "../api/client";

const REFRESH_MS = 15_000;

interface LiveStatus {
  status: Status | null;
  unreachable: boolean;
  applyPc: (pc: PcStatus) => void;
}

const LiveStatusContext = createContext<LiveStatus | null>(null);

export function LiveStatusProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<Status | null>(null);
  const [unreachable, setUnreachable] = useState(false);

  const refresh = useCallback(async () => {
    try {
      setStatus(await api<Status>("/status"));
      setUnreachable(false);
    } catch {
      setUnreachable(true);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const events = new EventSource(apiUrl("/status/events"));
    events.addEventListener("status", (event) => {
      setStatus(JSON.parse((event as MessageEvent<string>).data) as Status);
      setUnreachable(false);
    });
    events.onerror = () => void refresh();
    // Phones suspend streams in the background, so returning must re-read the true state.
    const onVisible = () => {
      if (document.visibilityState === "visible") void refresh();
    };
    const onOnline = () => void refresh();
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("online", onOnline);
    const timer = setInterval(() => void refresh(), REFRESH_MS);
    return () => {
      events.close();
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("online", onOnline);
      clearInterval(timer);
    };
  }, [refresh]);

  const applyPc = useCallback(
    (pc: PcStatus) => setStatus((current) => (current ? { ...current, pc } : current)),
    [],
  );

  return <LiveStatusContext.Provider value={{ status, unreachable, applyPc }}>{children}</LiveStatusContext.Provider>;
}

export function useLiveStatus(): LiveStatus {
  const value = useContext(LiveStatusContext);
  if (!value) throw new Error("useLiveStatus must be used inside LiveStatusProvider");
  return value;
}

export function usePcReady(): boolean {
  const { status, unreachable } = useLiveStatus();
  return !unreachable && status?.pc.state === "online-ready";
}
