import { ComputerCapture } from "../../capture/CapturePreview";
import { apiUrl } from "../../api/client";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, type PcStatus } from "../../api/client";
import type { components } from "../../api/schema";
import { useLiveStatus } from "../../app/LiveStatus";
import { useDrawerButton } from "../../app/Shell";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, Gauge, Menu, ScreenHeader } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { Icon } from "../../ui/Icon";
import "./computer.css";

type Snapshot = components["schemas"]["MetricsSnapshot"];
const duration = (seconds: number) => `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
const gb = (used: number, total: number) => `${(used / 1024 ** 3).toFixed(1)} / ${(total / 1024 ** 3).toFixed(1)} GB`;

export function Computer() {
  const { t } = useI18n();
  const { status, unreachable, applyPc } = useLiveStatus();
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [now, setNow] = useState(Date.now);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const [failure, setFailure] = useState<string | null>(null);
  // Power is a plugin; a node without it answers 404 and the actions go away quietly.
  const [powerMissing, setPowerMissing] = useState(false);
  const [monitorOff, setMonitorOff] = useState(false);
  const [confirm, setConfirm] = useState<"shutdown" | "reboot" | null>(null);
  const powerTrigger = useRef<HTMLElement | null>(null);
  useEffect(() => {
    const events = new EventSource(apiUrl("/metrics"));
    events.addEventListener("metrics", (event) => setSnapshot(JSON.parse((event as MessageEvent<string>).data) as Snapshot));
    // EventSource hides the status; a closed stream may be the monitor plugin being off (404).
    events.addEventListener("error", () => {
      if (events.readyState !== EventSource.CLOSED) return;
      api<Snapshot>("/metrics/snapshot").then(setSnapshot, (error) => { if (error instanceof ApiError && error.code === "not_found") setMonitorOff(true); });
    });
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => { events.close(); clearInterval(timer); };
  }, []);
  useEffect(() => {
    if (!confirm) return;
    return () => powerTrigger.current?.focus();
  }, [confirm]);
  const askPower = (action: "shutdown" | "reboot") => {
    const element = document.activeElement as HTMLElement | null;
    powerTrigger.current = element?.closest(".menu")?.querySelector("button") ?? element;
    setConfirm(action);
  };
  const pc = status?.pc;
  const state = unreachable || !pc ? "unknown" : pc.state;
  const online = state === "online-ready" || state === "online-no-session";
  const elapsed = pc ? Math.max(0, Math.floor((now - Date.parse(pc.since)) / 1000)) : 0;
  const next = state === "incompatible" ? pc?.updateTarget === "hub" ? t.next.incompatibleHub : t.next.incompatiblePc : t.next[state];
  const power = async (action: "wake" | "shutdown" | "reboot") => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true); setFailure(null);
    try { applyPc(await api<PcStatus>(`/power/${action}`, { method: "POST", body: action === "wake" ? undefined : { confirmed: true } })); }
    catch (error) { if (error instanceof ApiError && error.code === "not_found") setPowerMissing(true); else setFailure(fill(t.error.failed, { code: error instanceof ApiError ? error.code : "network" })); }
    finally { inFlight.current = false; setBusy(false); }
  };
  const host = snapshot?.pc;
  const memory = host?.memoryUsedBytes != null && host.memoryTotalBytes != null && host.memoryTotalBytes > 0;
  const powerActions = online && !powerMissing;
  const vram = host?.gpu?.vramUsedBytes != null && host.gpu.vramTotalBytes != null && host.gpu.vramTotalBytes > 0;
  return <>
    <ScreenHeader menuButton={useDrawerButton()} title={t.shell.computer} actions={powerActions && <Menu label={t.computer.actions} items={[{ label: t.action.reboot, onSelect: () => askPower("reboot") }]} />} />
    <div className="page computer-page">
      <div>
        <h1 className="headline" data-testid="pc-state">{t.state[state]}</h1>
        {pc && !unreachable && <p className="meta mono" data-testid="elapsed">{fill(t.computer.since, { elapsed: duration(elapsed) })}</p>}
        <p className="meta" data-testid="pc-next">{next}</p>
      </div>
      {unreachable && <Alert tone="danger">{t.error.unreachable}</Alert>}
      {failure && <Alert tone="danger">{failure}</Alert>}
      <ComputerCapture />
      {online && monitorOff && <p className="meta" data-testid="metrics-off">{t.metrics.off}</p>}
      {online && host && <section data-testid="pc-metrics">
        <h2 className="section-title">{t.pc}</h2>
        {snapshot?.stale && <p className="meta" data-testid="metrics-stale">{t.metrics.stale}</p>}
        <div data-testid="metric-cpu"><Gauge label={t.metrics.cpu} percent={host.cpuPercent ?? 0} value={host.cpuPercent == null ? t.metrics.notSupported : `${Math.round(host.cpuPercent)}%`} /></div>
        <div data-testid="metric-memory"><Gauge label={t.metrics.memory} percent={memory ? host.memoryUsedBytes! / host.memoryTotalBytes! * 100 : 0} value={memory ? `${Math.round(host.memoryUsedBytes! / host.memoryTotalBytes! * 100)}%` : t.metrics.notSupported} />{memory && <p className="meta mono">{gb(host.memoryUsedBytes!, host.memoryTotalBytes!)}</p>}</div>
        <div data-testid="metric-gpu"><Gauge label={t.metrics.gpu} percent={host.gpu?.usagePercent ?? 0} value={host.gpu?.usagePercent == null ? t.metrics.notSupported : `${Math.round(host.gpu.usagePercent)}%`} /></div>
        <div data-testid="metric-vram"><Gauge label="VRAM" percent={vram ? host.gpu!.vramUsedBytes! / host.gpu!.vramTotalBytes! * 100 : 0} value={vram ? `${Math.round(host.gpu!.vramUsedBytes! / host.gpu!.vramTotalBytes! * 100)}%` : t.metrics.notSupported} />{vram && <p className="meta mono">{gb(host.gpu!.vramUsedBytes!, host.gpu!.vramTotalBytes!)}</p>}</div>
      </section>}
      <div className="computer-actions">
        {!powerMissing && (state === "offline" || state === "wake-timeout") && <Button variant="primary" block data-testid="primary-action" disabled={busy} onClick={() => void power("wake")}><Icon name="power" />{state === "offline" ? t.action.wake : t.action.retry}</Button>}
        {powerActions && <Button variant="primary" block data-testid="primary-action" disabled={busy} onClick={() => askPower("shutdown")}><Icon name="power" />{t.action.shutdown}</Button>}
      </div>
    </div>
    {confirm && <Sheet title={confirm === "shutdown" ? t.confirm.shutdownTitle : t.confirm.rebootTitle} onClose={() => setConfirm(null)}>
      <p>{t.confirm.body}</p><div className="sheet-actions"><Button autoFocus onClick={() => setConfirm(null)}>{t.action.cancel}</Button><Button variant="danger" onClick={() => { void power(confirm); setConfirm(null); }}>{t.action[confirm]}</Button></div>
    </Sheet>}
  </>;
}
