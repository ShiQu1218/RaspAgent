import { useEffect, useRef, useState, type MouseEvent } from "react";
import { api, ApiError, apiUrl, selectedComputer } from "../api/client";
import type { components } from "../api/schema";
import { mapImagePoint } from "../hid/coords";
import { HidControls, type HidSettings, type MouseMode } from "../hid/HidControls";
import { useI18n } from "../i18n";
import { Alert, Button } from "../ui/primitives";
import { Sheet } from "../ui/Sheet";
import { setPendingAttachment } from "./pendingAttachment";
import { pollFrames, type FrameState } from "./poll";
import "./capture.css";

export type CaptureSettings = components["schemas"]["CaptureSettings"];

export function CapturePreview({
  computerId,
  hidEnabled = false,
  onDisabled,
}: {
  computerId?: number;
  hidEnabled?: boolean;
  onDisabled?: () => void;
}) {
  const { t } = useI18n();
  const [frame, setFrame] = useState<{ url: string | null; state: FrameState }>({ url: null, state: "stream_failed" });
  const [expanded, setExpanded] = useState(false);
  const [controlling, setControlling] = useState(false);
  const [mouseMode, setMouseMode] = useState<MouseMode>("left");
  const [marker, setMarker] = useState<{ left: number; top: number } | null>(null);
  const [hidError, setHidError] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const view = useRef<HTMLDivElement>(null);
  const stageImg = useRef<HTMLImageElement>(null);
  const lastPoint = useRef<{ x: number; y: number }>({ x: 0.5, y: 0.5 });

  useEffect(
    () =>
      pollFrames(apiUrl("/capture/frame", computerId), (url, state) => {
        setFrame({ url, state });
        if (state === "disabled") onDisabled?.();
      }),
    [computerId, onDisabled],
  );

  useEffect(() => {
    const leave = () => {
      if (!document.fullscreenElement) setExpanded(false);
    };
    document.addEventListener("fullscreenchange", leave);
    return () => {
      document.removeEventListener("fullscreenchange", leave);
      if (document.fullscreenElement === view.current) void document.exitFullscreen().catch(() => {});
    };
  }, []);

  const askAI = async () => {
    setAsking(true);
    try {
      const response = await fetch(apiUrl("/capture/frame", computerId), { cache: "no-store" });
      if (!response.ok) return;
      const blob = await response.blob();
      setPendingAttachment(new File([blob], "screen.jpg", { type: "image/jpeg" }));
      location.hash = "#/";
    } finally {
      setAsking(false);
    }
  };

  const sendMouse = (body: unknown) => {
    setHidError(null);
    void api("/hid/mouse", { method: "POST", body, computer: computerId }).catch((err) => {
      const code = err instanceof ApiError ? err.code : "network";
      const states = t.hid.states as Record<string, string>;
      setHidError(states[code] ?? t.error.unreachable);
    });
  };

  const onStageClick = (event: MouseEvent<HTMLImageElement>) => {
    const img = stageImg.current;
    if (!img) return;
    const rect = img.getBoundingClientRect();
    const pt = mapImagePoint(rect, img.naturalWidth || 1920, img.naturalHeight || 1080, event.clientX, event.clientY);
    if (!pt) return;
    lastPoint.current = pt;
    setMarker({ left: event.clientX - rect.left, top: event.clientY - rect.top });
    window.setTimeout(() => setMarker(null), 500);
    const body =
      mouseMode === "move"
        ? { action: "move", x: pt.x, y: pt.y }
        : mouseMode === "double"
          ? { action: "double_click", button: "left", x: pt.x, y: pt.y }
          : { action: "click", button: mouseMode, x: pt.x, y: pt.y };
    sendMouse(body);
  };

  const picture = frame.url ? (
    <img className="capture-image" src={frame.url} alt={t.capture.screen} />
  ) : (
    <p role="status">{t.capture.states[frame.state]}</p>
  );

  return (
    <section>
      <h2 className="section-title">{t.capture.screen}</h2>
      <div ref={view} className="capture-view">
        <button
          className="capture-open"
          aria-label={t.capture.fullscreen}
          disabled={!frame.url}
          onClick={() => {
            if (view.current?.requestFullscreen) void view.current.requestFullscreen().catch(() => setExpanded(true));
            else setExpanded(true);
          }}
        >
          {picture}
        </button>
        {frame.state === "no_signal" && <p role="status">{t.capture.states.no_signal}</p>}
      </div>
      {(hidEnabled || (frame.url && frame.state !== "no_signal")) && (
        <div className="capture-actions">
          {hidEnabled && (
            <Button variant="primary" onClick={() => setControlling(true)}>
              {t.hid.control}
            </Button>
          )}
          {frame.url && frame.state !== "no_signal" && (
            <Button disabled={asking} onClick={() => void askAI()}>
              {t.capture.askAi}
            </Button>
          )}
        </div>
      )}
      {expanded && (
        <Sheet title={t.capture.screen} onClose={() => setExpanded(false)}>
          <div className="capture-expanded">{picture}</div>
          <Button onClick={() => setExpanded(false)}>{t.capture.close}</Button>
        </Sheet>
      )}
      {controlling && (
        <Sheet title={t.hid.title} onClose={() => setControlling(false)}>
          <div className="capture-expanded">
            <div className="hid-stage hid-stage-active">
              {frame.url ? (
                <img
                  ref={stageImg}
                  className="capture-image"
                  src={frame.url}
                  alt={t.capture.screen}
                  onClick={onStageClick}
                />
              ) : (
                <p role="status">{t.capture.states[frame.state]}</p>
              )}
              {marker && <span className="hid-marker" style={{ left: marker.left, top: marker.top }} />}
            </div>
            <p className="meta">{t.hid.controlHint}</p>
            {hidError && <Alert tone="danger">{hidError}</Alert>}
            <HidControls
              computerId={computerId}
              mouseMode={mouseMode}
              onMouseMode={setMouseMode}
              onScroll={(wheel) => sendMouse({ action: "scroll", x: lastPoint.current.x, y: lastPoint.current.y, wheel })}
            />
          </div>
          <Button onClick={() => setControlling(false)}>{t.capture.close}</Button>
        </Sheet>
      )}
    </section>
  );
}

export function ComputerCapture() {
  const { t } = useI18n();
  const [captureOn, setCaptureOn] = useState(false);
  const [hidOn, setHidOn] = useState(false);
  useEffect(() => {
    let current = true;
    const sel = selectedComputer();
    api<CaptureSettings>("/settings/capture").then(
      (value) => {
        if (current) setCaptureOn(value.enabled && String(value.computerId) === sel);
      },
      () => {},
    );
    api<HidSettings>("/settings/hid").then(
      (value) => {
        if (current) setHidOn(value.enabled && String(value.computerId) === sel);
      },
      () => {},
    );
    return () => {
      current = false;
    };
  }, []);

  if (captureOn) {
    return <CapturePreview hidEnabled={hidOn} onDisabled={() => setCaptureOn(false)} />;
  }
  if (hidOn) {
    return (
      <section>
        <h2 className="section-title">{t.hid.title}</h2>
        <HidControls />
      </section>
    );
  }
  return null;
}
