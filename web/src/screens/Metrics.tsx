import { useEffect, useState } from "react";
import type { components } from "../api/schema";
import { useI18n, fill } from "../i18n";

type Snapshot = components["schemas"]["MetricsSnapshot"];
type Host = components["schemas"]["HostMetrics"];

const GB = 1024 ** 3;

function gigabytes(used: number, total: number) {
  return `${(used / GB).toFixed(1)} / ${(total / GB).toFixed(1)} GB`;
}

function rate(bytesPerSecond: number) {
  if (bytesPerSecond >= 1024 ** 2) return `${(bytesPerSecond / 1024 ** 2).toFixed(1)} MB/s`;
  return `${(bytesPerSecond / 1024).toFixed(0)} KB/s`;
}

function Row({ label, value, percent, testId }: { label: string; value: string; percent?: number; testId?: string }) {
  const { t } = useI18n();
  return (
    <div className={value === t.metrics.notSupported ? "metric unsupported" : "metric"} data-testid={testId}>
      <dt>{label}</dt>
      <dd>{value}</dd>
      {percent !== undefined && (
        <span className="meter" aria-hidden="true">
          <span style={{ transform: `scaleX(${Math.min(percent, 100) / 100})` }} />
        </span>
      )}
    </div>
  );
}

function HostPanel({ title, host, testId, isPi }: { title: string; host: Host; testId: string; isPi: boolean }) {
  const { t } = useI18n();
  const m = t.metrics;
  const memory =
    host.memoryUsedBytes != null && host.memoryTotalBytes != null
      ? { value: gigabytes(host.memoryUsedBytes, host.memoryTotalBytes), percent: (host.memoryUsedBytes / host.memoryTotalBytes) * 100 }
      : { value: m.notSupported };
  const gpu = host.gpu;
  const gpuParts = gpu
    ? [
        gpu.usagePercent != null ? `${Math.round(gpu.usagePercent)}%` : null,
        gpu.vramUsedBytes != null && gpu.vramTotalBytes != null ? gigabytes(gpu.vramUsedBytes, gpu.vramTotalBytes) : null,
        gpu.tempC != null ? `${Math.round(gpu.tempC)}°C` : null,
        gpu.powerWatts != null ? `${Math.round(gpu.powerWatts)} W` : null,
      ].filter(Boolean)
    : [];
  return (
    <section className="metrics" data-testid={testId}>
      <h2>{title}</h2>
      <dl>
        <Row
          label={m.cpu}
          testId="metric-cpu"
          value={host.cpuPercent != null ? `${Math.round(host.cpuPercent)}%` : m.notSupported}
          percent={host.cpuPercent ?? undefined}
        />
        <Row label={m.memory} testId="metric-memory" value={memory.value} percent={memory.percent} />
        {isPi ? (
          <>
            <Row label={m.temp} value={host.cpuTempC != null ? `${Math.round(host.cpuTempC)}°C` : m.notSupported} />
            {host.throttled != null && <Row label={m.throttled} value={host.throttled ? m.yes : m.no} />}
          </>
        ) : (
          <>
            <Row
              label={m.gpu}
              testId="metric-gpu"
              value={gpuParts.length ? gpuParts.join(" · ") : m.notSupported}
              percent={gpu?.usagePercent ?? undefined}
            />
            <Row label={m.cpuTemp} value={host.cpuTempC != null ? `${Math.round(host.cpuTempC)}°C` : m.notSupported} />
          </>
        )}
        {host.disks?.map((disk) => (
          <Row
            key={disk.mount}
            label={fill(m.disk, { mount: disk.mount })}
            value={gigabytes(disk.usedBytes, disk.totalBytes)}
            percent={(disk.usedBytes / disk.totalBytes) * 100}
          />
        ))}
        {host.netRxBytesPerSec != null && host.netTxBytesPerSec != null && (
          <Row
            label={m.network}
            value={`${m.down} ${rate(host.netRxBytesPerSec)} · ${m.up} ${rate(host.netTxBytesPerSec)}`}
          />
        )}
      </dl>
    </section>
  );
}

export function Metrics({ pcOnline }: { pcOnline: boolean }) {
  const { t } = useI18n();
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  useEffect(() => {
    const events = new EventSource("/api/v1/metrics");
    events.addEventListener("metrics", (event) => {
      setSnapshot(JSON.parse((event as MessageEvent<string>).data) as Snapshot);
    });
    return () => events.close();
  }, []);
  if (!snapshot) return null;
  return (
    <>
      {snapshot.stale && (
        <p className="stale" data-testid="metrics-stale">
          {t.metrics.stale}
        </p>
      )}
      <div className={snapshot.stale ? "metrics-group is-stale" : "metrics-group"}>
        {pcOnline && <HostPanel title={t.pc} host={snapshot.pc} testId="pc-metrics" isPi={false} />}
        <HostPanel title={t.pi} host={snapshot.pi} testId="pi-metrics" isPi />
      </div>
    </>
  );
}
