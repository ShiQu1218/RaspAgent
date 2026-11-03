import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError, type PcStatus } from "../../api/client";
import type { components } from "../../api/schema";
import { useLiveStatus } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { NewToken } from "../AIClients";
import { finishWizard, saveWizardStep, wizardStep, WIZARD_STEPS, type WizardStep } from "./progress";

type Schemas = components["schemas"];

const RELEASES_URL = "https://github.com/ShiQu1218/raspberry-agent/releases/latest";
const TICK_MS = 1000;

function OwnerStep({ onNext }: { onNext: () => void }) {
  const { t } = useI18n();
  const w = t.wizard;
  const [failure, setFailure] = useState<string | null>(null);
  const claim = async () => {
    setFailure(null);
    try {
      await api("/setup", { method: "PUT", body: { step: "owner", completed: false } });
      onNext();
    } catch (error) {
      if (error instanceof ApiError && error.code === "owner_required") setFailure(w.ownerTaken);
      else setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };
  return (
    <>
      <p>{w.ownerBody}</p>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <button type="button" className="button primary" onClick={() => void claim()}>
        {w.ownerAction}
      </button>
    </>
  );
}

function PairStep({ onNext }: { onNext: () => void }) {
  const { t } = useI18n();
  const w = t.wizard;
  const paired = useLiveStatus().status?.pc.state !== "unpaired";
  const [pairing, setPairing] = useState<{ code: string; expiresAt: string } | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [failure, setFailure] = useState<string | null>(null);

  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(timer);
  }, []);

  const issue = async () => {
    setFailure(null);
    try {
      setPairing(await api<{ code: string; expiresAt: string }>("/pairing/code", { method: "POST" }));
      setNow(Date.now());
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };

  if (paired) {
    return (
      <>
        <p className="success" role="status">
          {w.paired}
        </p>
        <button type="button" className="button primary" onClick={onNext}>
          {w.next}
        </button>
      </>
    );
  }
  const secondsLeft = pairing ? Math.ceil((new Date(pairing.expiresAt).getTime() - now) / 1000) : 0;
  return (
    <>
      <p>{w.pairBody}</p>
      <pre className="command" data-testid="hub-address">
        {location.origin}
      </pre>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {pairing && secondsLeft > 0 && (
        <>
          <p className="pairing-code" data-testid="pairing-code">
            {pairing.code}
          </p>
          <p className="muted" data-testid="pairing-countdown">
            {fill(w.pairLeft, { time: `${Math.floor(secondsLeft / 60)}:${String(secondsLeft % 60).padStart(2, "0")}` })}
          </p>
        </>
      )}
      {pairing && secondsLeft <= 0 && <p className="error-text">{w.pairExpired}</p>}
      <button type="button" className={pairing ? "button" : "button primary"} onClick={() => void issue()}>
        {pairing ? w.pairRenew : t.action.pair}
      </button>
    </>
  );
}

function WakeStep({ onNext }: { onNext: () => void }) {
  const { t } = useI18n();
  const w = t.wizard;
  const { status, applyPc } = useLiveStatus();
  const state = status?.pc.state;
  const online = state === "online-ready" || state === "online-no-session";
  const [tested, setTested] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const test = async () => {
    setFailure(null);
    setTested(true);
    try {
      applyPc(await api<PcStatus>("/power/wake", { method: "POST" }));
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };

  return (
    <>
      <p>{w.wakeBody}</p>
      <ul className="checks">
        <li>{t.checks.bios}</li>
        <li>{t.checks.cable}</li>
        <li>{t.checks.lan}</li>
      </ul>
      {online && (
        <p className="success" role="status">
          {tested ? w.wakeWorked : w.wakeOn}
        </p>
      )}
      {state === "waking" && (
        <p className="muted" role="status">
          {t.next.waking}
        </p>
      )}
      {tested && state === "wake-timeout" && (
        <p role="alert" className="alert">
          {w.wakeFailed}
        </p>
      )}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {!online && (
        <button type="button" className="button primary" disabled={state === "waking"} onClick={() => void test()}>
          {w.wakeTest}
        </button>
      )}
      <button type="button" className="button" onClick={onNext}>
        {online ? w.next : w.skip}
      </button>
    </>
  );
}

function McpStep({ onNext }: { onNext: () => void }) {
  const { t } = useI18n();
  const w = t.wizard;
  const [name, setName] = useState(w.mcpDefaultName);
  const [created, setCreated] = useState<Schemas["AiClientCreated"] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setFailure(null);
    try {
      setCreated(await api<Schemas["AiClientCreated"]>("/ai-clients", { method: "POST", body: { name: name.trim() } }));
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };

  return (
    <>
      <p>{w.mcpBody}</p>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {created ? (
        <NewToken created={created} onDone={onNext} />
      ) : (
        <>
          <form className="form" onSubmit={(event) => void create(event)}>
            <label>
              {t.ai.newName}
              <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
            </label>
            <button type="submit" className="button primary" disabled={!name.trim()}>
              {t.ai.create}
            </button>
          </form>
          <button type="button" className="button" onClick={onNext}>
            {w.skip}
          </button>
        </>
      )}
    </>
  );
}

/** Optional steps point to the real screen, and the banner brings the person back here. */
function LinkStep({ body, href, label, onNext }: { body: string; href: string; label: string; onNext: () => void }) {
  const { t } = useI18n();
  return (
    <>
      <p>{body}</p>
      <a className="button link-button" href={href}>
        {label}
      </a>
      <button type="button" className="button primary" onClick={onNext}>
        {t.wizard.next}
      </button>
    </>
  );
}

export function Wizard() {
  const { t } = useI18n();
  const w = t.wizard;
  const [step, setStep] = useState<WizardStep | null>(wizardStep);

  useEffect(() => {
    if (step) return;
    // A recorded owner means this step already happened, possibly on another device.
    api<Schemas["SetupState"]>("/setup").then(
      (state) => setStep(state.step === "owner" ? "owner" : "agent"),
      () => setStep("owner"),
    );
  }, [step]);

  useEffect(() => {
    if (step) saveWizardStep(step);
  }, [step]);

  if (!step) return <main className="screen" aria-busy="true" />;

  const index = WIZARD_STEPS.indexOf(step);
  const next = () => {
    const following = WIZARD_STEPS[index + 1];
    if (following) {
      setStep(following);
      return;
    }
    finishWizard();
    location.hash = "#/home";
  };

  const body = {
    owner: <OwnerStep onNext={next} />,
    agent: (
      <>
        <p>{w.agentBody}</p>
        <a className="button link-button" href={RELEASES_URL} target="_blank" rel="noopener noreferrer">
          {w.agentDownload}
        </a>
        <p className="note">{w.agentSmartScreen}</p>
        <button type="button" className="button primary" onClick={next}>
          {w.next}
        </button>
      </>
    ),
    pair: <PairStep onNext={next} />,
    wake: <WakeStep onNext={next} />,
    shares: <LinkStep body={w.sharesBody} href="#/shares" label={w.sharesLink} onNext={next} />,
    engine: <LinkStep body={w.engineBody} href="#/engines" label={w.engineLink} onNext={next} />,
    mcp: <McpStep onNext={next} />,
  }[step];

  return (
    <main className="screen wizard">
      <p className="muted" data-testid="wizard-progress">
        {fill(w.progress, { step: String(index + 1), total: String(WIZARD_STEPS.length) })}
      </p>
      <h1 className="screen-title">{w.titles[step]}</h1>
      {body}
      <a className="text-action" href="#/home">
        {w.leave}
      </a>
    </main>
  );
}
