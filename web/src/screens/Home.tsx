import { useEffect, useRef, useState } from "react";
import { api, ApiError, type PcState, type PcStatus } from "../api/client";
import { ConfirmAction } from "../app/ConfirmAction";
import { useLiveStatus } from "../app/LiveStatus";
import { fill, useI18n } from "../i18n";
import { Metrics } from "./Metrics";

// Matches the Hub's wake and shutdown timeouts.
const TRANSITION_LIMIT_S = 180;
const clockFormat = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

function formatSeconds(total: number) {
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
}

function useElapsed(since: string | undefined, active: boolean) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active, since]);
  // The phone's clock can run behind the Hub's.
  return since ? Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000)) : 0;
}

type Link = "live" | "off" | "moving" | "unknown";

function pcLinkFor(state: PcState | undefined, unreachable: boolean): Link {
  if (unreachable || !state) return "unknown";
  if (state === "waking" || state === "shutting-down") return "moving";
  if (state === "online-ready" || state === "online-no-session" || state === "incompatible") return "live";
  return "off";
}

function PowerPath({ link, unreachable, progress }: { link: Link; unreachable: boolean; progress: number }) {
  const { t } = useI18n();
  return (
    <div className="path" aria-hidden="true">
      <span className="node live">{t.phone}</span>
      <span className={`link ${unreachable ? "unknown" : "live"}`} />
      <span className={`node ${unreachable ? "unknown" : "live"}`}>{t.pi}</span>
      <span className={`link ${link}`}>
        {link === "moving" && <span className="fill" style={{ transform: `scaleX(${progress})` }} />}
      </span>
      <span className={`node ${link}`}>{t.pc}</span>
    </div>
  );
}

export function Home() {
  const { t } = useI18n();
  const { status, unreachable, applyPc } = useLiveStatus();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [pairing, setPairing] = useState<{ code: string; expiresAt: string } | null>(null);
  const inFlight = useRef(false);

  const pc = status?.pc;
  const moving = pc?.state === "waking" || pc?.state === "shutting-down";
  const elapsed = useElapsed(pc?.since, moving);

  if (!status && !unreachable) return <main className="home" aria-busy="true" />;

  const run = async (work: () => Promise<void>) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setFailure(null);
    try {
      await work();
    } catch (error) {
      setFailure(fill(t.error.failed, { code: error instanceof ApiError ? error.code : "network" }));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };
  const power = (action: "wake" | "shutdown" | "reboot") =>
    run(async () => {
      const body = action === "wake" ? undefined : { confirmed: true };
      applyPc(await api<PcStatus>(`/power/${action}`, { method: "POST", body }));
    });
  const getPairingCode = () =>
    run(async () => setPairing(await api<{ code: string; expiresAt: string }>("/pairing/code", { method: "POST" })));

  // Never show the last known PC state as if it were current while the Hub is unreachable.
  const stateKey = unreachable || !pc ? "unknown" : pc.state;
  const next =
    stateKey === "incompatible"
      ? pc?.updateTarget === "hub"
        ? t.next.incompatibleHub
        : t.next.incompatiblePc
      : t.next[stateKey];
  const online = stateKey === "online-ready" || stateKey === "online-no-session";

  return (
    <main className="home">
      <div className="lead">
        <p className="subject">{t.pc}</p>
        <h1 data-testid="pc-state" className={`state-${stateKey}`}>
          {t.state[stateKey]}
        </h1>
        <p data-testid="pc-next" className="next">
          {next}
        </p>
      </div>

      <PowerPath
        link={pcLinkFor(pc?.state, unreachable)}
        unreachable={unreachable}
        progress={Math.min(elapsed / TRANSITION_LIMIT_S, 1)}
      />
      {moving && !unreachable && (
        <p className="elapsed" data-testid="elapsed">
          {fill(t.elapsed, { elapsed: formatSeconds(elapsed), limit: formatSeconds(TRANSITION_LIMIT_S) })}
        </p>
      )}

      {unreachable && (
        <p role="alert" className="alert">
          {t.error.unreachable}
        </p>
      )}
      {failure && !unreachable && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}

      {!unreachable && <Metrics pcOnline={online} />}

      {stateKey === "wake-timeout" && (
        <section className="panel">
          <h2>{t.checks.title}</h2>
          <ul>
            <li>{t.checks.bios}</li>
            <li>{t.checks.cable}</li>
            <li>{t.checks.lan}</li>
          </ul>
        </section>
      )}

      {pairing && stateKey === "unpaired" && (
        <section className="panel">
          <h2>{t.pairing.code}</h2>
          <p className="code">{pairing.code}</p>
          <p className="muted">{fill(t.pairing.expires, { time: clockFormat.format(new Date(pairing.expiresAt)) })}</p>
        </section>
      )}

      {status && !unreachable && (
        <dl className="facts">
          <div>
            <dt>{t.facts.since}</dt>
            <dd>{clockFormat.format(new Date(status.pc.since))}</dd>
          </div>
          <div>
            <dt>{t.facts.agent}</dt>
            <dd>{status.pc.agentVersion ?? "—"}</dd>
          </div>
          <div>
            <dt>{t.facts.hub}</dt>
            <dd>{status.hubVersion}</dd>
          </div>
        </dl>
      )}

      <div className="actions">
        {(stateKey === "offline" || stateKey === "wake-timeout") && (
          <button
            type="button"
            className="button primary"
            data-testid="primary-action"
            disabled={busy}
            onClick={() => void power("wake")}
          >
            {stateKey === "offline" ? t.action.wake : t.action.retry}
          </button>
        )}
        {stateKey === "unpaired" && (
          <button
            type="button"
            className="button primary"
            data-testid="primary-action"
            disabled={busy}
            onClick={() => void getPairingCode()}
          >
            {t.action.pair}
          </button>
        )}
        {online && (
          <>
            <ConfirmAction
              label={t.action.reboot}
              title={t.confirm.rebootTitle}
              body={t.confirm.body}
              className="button"
              disabled={busy}
              onConfirm={() => void power("reboot")}
            />
            <ConfirmAction
              label={t.action.shutdown}
              title={t.confirm.shutdownTitle}
              body={t.confirm.body}
              className="button primary"
              disabled={busy}
              testId="primary-action"
              onConfirm={() => void power("shutdown")}
            />
          </>
        )}
      </div>
    </main>
  );
}
