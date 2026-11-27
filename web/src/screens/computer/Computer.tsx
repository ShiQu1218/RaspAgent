import { ComputerCapture } from "../../capture/CapturePreview";
import { ComputerPicker } from "../../app/ComputerPicker";
import { apiUrl } from "../../api/client";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, type PcStatus } from "../../api/client";
import type { components } from "../../api/schema";
import { useLiveStatus } from "../../app/LiveStatus";
import { useDrawerButton } from "../../app/Shell";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, Gauge, ListGroup, ListRow, Menu, ScreenHeader } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { Icon } from "../../ui/Icon";
import "./computer.css";

type Snapshot = components["schemas"]["MetricsSnapshot"];
interface HistoryPoint {
  at: number;
  cpuPercent?: number;
  gpuPercent?: number;
  gpuTempC?: number;
}
const duration = (seconds: number) => `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
const gb = (used: number, total: number) => `${(used / 1024 ** 3).toFixed(1)} / ${(total / 1024 ** 3).toFixed(1)} GB`;
const size = (bytes: number) => bytes < 1024 ** 3 ? `${Math.round(bytes / 1024 ** 2)} MB` : `${(bytes / 1024 ** 3).toFixed(1)} GB`;

function Sparkline({ values }: { values: number[] }) {
  if (values.length < 2) return null;
  const w = 160;
  const h = 28;
  const pts = values.map((v, i) => {
    const x = (i / (values.length - 1)) * w;
    const clamped = Math.max(0, Math.min(100, v));
    const y = h - (clamped / 100) * (h - 4) - 2;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
  return <svg className="sparkline" viewBox={`0 0 ${w} ${h}`} aria-hidden="true"><polyline fill="none" stroke="currentColor" strokeWidth="2" points={pts} /></svg>;
}

export function Computer() {
  const { t } = useI18n();
  const { status, unreachable, applyPc } = useLiveStatus();
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [history, setHistory] = useState<HistoryPoint[]>([]);
  const [now, setNow] = useState(Date.now);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<"shutdown" | "reboot" | "sleep" | null>(null);
  const powerTrigger = useRef<HTMLElement | null>(null);
  useEffect(() => {
    let active = true;
    void api<{ points: HistoryPoint[] }>("/metrics/history").then((res) => {
      if (active && Array.isArray(res.points)) setHistory(res.points);
    }, () => {});
    const events = new EventSource(apiUrl("/metrics"));
    events.addEventListener("metrics", (event) => {
      const next = JSON.parse((event as MessageEvent<string>).data) as Snapshot;
      setSnapshot(next);
      if (!next.stale && next.pc) {
        setHistory((prev) => {
          const ts = Date.now();
          if (prev.length > 0 && ts - prev[prev.length - 1].at < 10_000) return prev;
          const pt: HistoryPoint = { at: ts, cpuPercent: next.pc.cpuPercent ?? undefined, gpuPercent: next.pc.gpu?.usagePercent ?? undefined, gpuTempC: next.pc.gpu?.tempC ?? undefined };
          return [...prev.slice(-359), pt];
        });
      }
    });
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => { active = false; events.close(); clearInterval(timer); };
  }, []);
  useEffect(() => {
    if (!confirm) return;
    return () => powerTrigger.current?.focus();
  }, [confirm]);
  const askPower = (action: "shutdown" | "reboot" | "sleep") => {
    const element = document.activeElement as HTMLElement | null;
    powerTrigger.current = element?.closest(".menu")?.querySelector("button") ?? element;
    setConfirm(action);
  };
  const pc = status?.pc;
  const state = unreachable || !pc ? "unknown" : pc.state;
  const online = state === "online-ready" || state === "online-no-session";
  const elapsed = pc ? Math.max(0, Math.floor((now - Date.parse(pc.since)) / 1000)) : 0;
  const next = state === "incompatible" ? pc?.updateTarget === "hub" ? t.next.incompatibleHub : t.next.incompatiblePc : t.next[state];
  const power = async (action: "wake" | "shutdown" | "reboot" | "sleep" | "lock") => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true); setFailure(null);
    try {
      const needsConfirm = action === "shutdown" || action === "reboot" || action === "sleep";
      const result = await api<PcStatus | undefined>(`/power/${action}`, { method: "POST", body: needsConfirm ? { confirmed: true } : undefined });
      if (result) applyPc(result);
    }
    catch (error) { setFailure(fill(t.error.failed, { code: error instanceof ApiError ? error.code : "network" })); }
    finally { inFlight.current = false; setBusy(false); }
  };
  const host = snapshot?.pc;
  const memory = host?.memoryUsedBytes != null && host.memoryTotalBytes != null && host.memoryTotalBytes > 0;
  const vram = host?.gpu?.vramUsedBytes != null && host.gpu.vramTotalBytes != null && host.gpu.vramTotalBytes > 0;
  const cpuSeries = history.flatMap((p) => p.cpuPercent == null ? [] : [p.cpuPercent]);
  const gpuSeries = history.flatMap((p) => p.gpuPercent == null ? [] : [p.gpuPercent]);
  return <>
    <ScreenHeader menuButton={useDrawerButton()} title={t.shell.computer} actions={online && <Menu label={t.computer.actions} items={[
      { label: t.action.lock, onSelect: () => void power("lock") },
      { label: t.action.sleep, onSelect: () => askPower("sleep") },
      { label: t.action.reboot, onSelect: () => askPower("reboot") },
    ]} />} />
    <div className="page computer-page">
      <ComputerPicker />
      <div>
        <h1 className="headline" data-testid="pc-state">{t.state[state]}</h1>
        {pc && !unreachable && <p className="meta mono" data-testid="elapsed">{fill(t.computer.since, { elapsed: duration(elapsed) })}</p>}
        <p className="meta" data-testid="pc-next">{next}</p>
      </div>
      {unreachable && <Alert tone="danger">{t.error.unreachable}</Alert>}
      {failure && <Alert tone="danger">{failure}</Alert>}
      <ComputerCapture />
      {online && host && <section data-testid="pc-metrics">
        {snapshot?.stale && <p className="meta" data-testid="metrics-stale">{t.metrics.stale}</p>}
        <div data-testid="metric-cpu"><Gauge label={t.metrics.cpu} percent={host.cpuPercent ?? 0} value={host.cpuPercent == null ? t.metrics.notSupported : `${Math.round(host.cpuPercent)}%`} /><Sparkline values={cpuSeries} /></div>
        <div data-testid="metric-memory"><Gauge label={t.metrics.memory} percent={memory ? host.memoryUsedBytes! / host.memoryTotalBytes! * 100 : 0} value={memory ? `${Math.round(host.memoryUsedBytes! / host.memoryTotalBytes! * 100)}%` : t.metrics.notSupported} />{memory && <p className="meta mono">{gb(host.memoryUsedBytes!, host.memoryTotalBytes!)}</p>}</div>
        <div data-testid="metric-gpu"><Gauge label={t.metrics.gpu} percent={host.gpu?.usagePercent ?? 0} value={host.gpu?.usagePercent == null ? t.metrics.notSupported : `${Math.round(host.gpu.usagePercent)}%${host.gpu.tempC != null ? ` · ${Math.round(host.gpu.tempC)}°C` : ""}`} /><Sparkline values={gpuSeries} /></div>
        <div data-testid="metric-vram"><Gauge label="VRAM" percent={vram ? host.gpu!.vramUsedBytes! / host.gpu!.vramTotalBytes! * 100 : 0} value={vram ? `${Math.round(host.gpu!.vramUsedBytes! / host.gpu!.vramTotalBytes! * 100)}%` : t.metrics.notSupported} />{vram && <p className="meta mono">{gb(host.gpu!.vramUsedBytes!, host.gpu!.vramTotalBytes!)}</p>}</div>
        {host.apps?.length ? <ListGroup title={t.metrics.apps}>
          {host.apps.map((app) => <ListRow key={app.name} testId="app-row" label={app.name}
            detail={[size(app.memoryBytes), app.gpuPercent == null ? null : `GPU ${Math.round(app.gpuPercent)}%`, app.processes > 1 ? fill(t.metrics.processes, { count: String(app.processes) }) : null].filter(Boolean).join(" · ")}
            value={<span className="mono">{Math.round(app.cpuPercent)}%</span>} />)}
        </ListGroup> : null}
      </section>}
      <div className="computer-actions">
        {(state === "offline" || state === "wake-timeout") && <Button variant="primary" block data-testid="primary-action" disabled={busy} onClick={() => void power("wake")}><Icon name="power" />{state === "offline" ? t.action.wake : t.action.retry}</Button>}
        {online && <Button variant="primary" block data-testid="primary-action" disabled={busy} onClick={() => askPower("shutdown")}><Icon name="power" />{t.action.shutdown}</Button>}
        {state === "unpaired" && <Button href="#/settings/computer">{t.computer.pairing}</Button>}
      </div>
    </div>
    {confirm && <Sheet title={confirm === "shutdown" ? t.confirm.shutdownTitle : confirm === "reboot" ? t.confirm.rebootTitle : t.confirm.sleepTitle} onClose={() => setConfirm(null)}>
      <p>{confirm === "sleep" ? t.confirm.sleepBody : t.confirm.body}</p><div className="sheet-actions"><Button autoFocus onClick={() => setConfirm(null)}>{t.action.cancel}</Button><Button variant="danger" onClick={() => { void power(confirm); setConfirm(null); }}>{t.action[confirm]}</Button></div>
    </Sheet>}
  </>;
}
