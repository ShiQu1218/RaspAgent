import { useEffect, useRef, useState } from "react";
import { api, apiUrl, selectedComputer } from "../api/client";
import type { components } from "../api/schema";
import { useI18n } from "../i18n";
import { Button } from "../ui/primitives";
import { Sheet } from "../ui/Sheet";
import { pollFrames, type FrameState } from "./poll";
import "./capture.css";
export type CaptureSettings = components["schemas"]["CaptureSettings"];
export function CapturePreview({ computerId, onDisabled }: { computerId?: number; onDisabled?: () => void }) {
  const { t } = useI18n();
  const [frame, setFrame] = useState<{ url: string | null; state: FrameState }>({ url: null, state: "stream_failed" });
  const [expanded, setExpanded] = useState(false);
  const view = useRef<HTMLDivElement>(null);
  useEffect(() => pollFrames(apiUrl("/capture/frame", computerId), (url, state) => { setFrame({ url, state }); if (state === "disabled") onDisabled?.(); }), [computerId, onDisabled]);
  useEffect(() => {
    const leave = () => { if (!document.fullscreenElement) setExpanded(false); };
    document.addEventListener("fullscreenchange", leave);
    return () => { document.removeEventListener("fullscreenchange", leave); if (document.fullscreenElement === view.current) void document.exitFullscreen().catch(() => {}); };
  }, []);
  const picture = frame.url ? <img className="capture-image" src={frame.url} alt={t.capture.screen} /> : <p role="status">{t.capture.states[frame.state]}</p>;
  return <section>
    <h2 className="section-title">{t.capture.screen}</h2>
    <div ref={view} className="capture-view">
      <button className="capture-open" aria-label={t.capture.fullscreen} disabled={!frame.url} onClick={() => {
        if (view.current?.requestFullscreen) void view.current.requestFullscreen().catch(() => setExpanded(true));
        else setExpanded(true);
      }}>{picture}</button>
      {frame.state === "no_signal" && <p role="status">{t.capture.states.no_signal}</p>}
    </div>
    {expanded && <Sheet title={t.capture.screen} onClose={() => setExpanded(false)}><div className="capture-expanded">{picture}</div><Button onClick={() => setExpanded(false)}>{t.capture.close}</Button></Sheet>}
  </section>;
}
export function ComputerCapture() {
  const [enabled, setEnabled] = useState(false);
  useEffect(() => { let current = true; api<CaptureSettings>("/settings/capture").then(value => { if (current) setEnabled(value.enabled && String(value.computerId) === selectedComputer()); }, () => {}); return () => { current = false; }; }, []);
  return enabled ? <CapturePreview onDisabled={() => setEnabled(false)} /> : null;
}
