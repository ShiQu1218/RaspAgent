import { useEffect, useState } from "react";
import { api, ApiError, type PcStatus } from "../../api/client";
import type { components } from "../../api/schema";
import { useLiveStatus } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { Progress } from "../../ui/Progress";
import { AgentForm } from "../settings/AgentForm";
import { useDrawerButton } from "../../app/Shell";
import { Button, Disclosure, ScreenHeader } from "../../ui/primitives";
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
      <Button type="button" variant="primary" onClick={() => void claim()}>
        {w.ownerAction}
      </Button>
    </>
  );
}

export function PairStep({ onNext }: { onNext?: () => void }) {
  const { t } = useI18n();
  const w = t.wizard;
  const state = useLiveStatus().status?.pc.state;
  const paired = !!state && state !== "unpaired";
  useEffect(() => { if (paired) onNext?.(); }, [paired, onNext]);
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

  const secondsLeft = pairing ? Math.ceil((new Date(pairing.expiresAt).getTime() - now) / 1000) : 0;
  return (
    <>
      <p>{w.agentBody}</p>
      <a className="btn" href={RELEASES_URL} target="_blank" rel="noreferrer">{w.agentDownload}</a>
      <Disclosure summary={t.work.details}><p className="meta">{w.agentSmartScreen}</p></Disclosure>
      <p>{w.pairBody}</p>
      <pre className="mono" data-testid="hub-address">
        {location.origin}
      </pre>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {pairing && secondsLeft > 0 && (
        <>
          <p className="headline mono" data-testid="pairing-code">
            {pairing.code}
          </p>
          <p className="meta" data-testid="pairing-countdown">
            {fill(w.pairLeft, { time: `${Math.floor(secondsLeft / 60)}:${String(secondsLeft % 60).padStart(2, "0")}` })}
          </p>
        </>
      )}
      {pairing && secondsLeft <= 0 && <p className="alert">{w.pairExpired}</p>}
      <Button type="button" variant={pairing ? "secondary" : "primary"} onClick={() => void issue()}>
        {pairing ? w.pairRenew : t.action.pair}
      </Button>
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
      {(failure || state === "wake-timeout") ? <ul>
        <li>{t.checks.bios}</li>
        <li>{t.checks.cable}</li>
        <li>{t.checks.lan}</li>
      </ul> : <Disclosure summary={t.checks.title}><ul><li>{t.checks.bios}</li><li>{t.checks.cable}</li><li>{t.checks.lan}</li></ul></Disclosure>}
      {online && (
        <p className="meta" role="status">
          {tested ? w.wakeWorked : w.wakeOn}
        </p>
      )}
      {state === "waking" && (
        <p className="meta" role="status">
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
        <Button type="button" variant="primary" disabled={state === "waking"} onClick={() => void test()}>
          {w.wakeTest}
        </Button>
      )}
      <Button type="button" onClick={onNext}>
        {online ? w.next : w.skip}
      </Button>
    </>
  );
}

export function Wizard() {
  const { t } = useI18n();
  const w = t.wizard;
  const menuButton = useDrawerButton();
  const [step, setStep] = useState<WizardStep | null>(wizardStep);

  useEffect(() => {
    if (step) return;
    // A recorded owner means this step already happened, possibly on another device.
    api<Schemas["SetupState"]>("/setup").then(
      (state) => setStep(state.step === "owner" ? "owner" : "pair"),
      () => setStep("owner"),
    );
  }, [step]);

  useEffect(() => {
    if (step) saveWizardStep(step);
  }, [step]);

  if (!step) return <><ScreenHeader menuButton={menuButton} /><div className="page" aria-busy="true" /></>;

  const index = WIZARD_STEPS.indexOf(step);
  const next = () => {
    const following = WIZARD_STEPS[index + 1];
    if (following) {
      setStep(following);
      return;
    }
    finishWizard();
    location.hash = "#/";
  };

  const body = {
    owner: <OwnerStep onNext={next} />,
    pair: <PairStep onNext={next} />,
    wake: <WakeStep onNext={next} />,
    assistant: <><AgentForm embedded agent={null} onDone={next} /><Button onClick={next}>{w.skip}</Button></>,
  }[step];

  return (
    <><ScreenHeader menuButton={menuButton} /><div className="page settings-page">
      <p className="meta" data-testid="wizard-progress">
        {fill(w.progress, { step: String(index + 1), total: String(WIZARD_STEPS.length) })}
      </p>
      <Progress label={fill(w.progress, { step: String(index + 1), total: String(WIZARD_STEPS.length) })} percent={(index + 1) / WIZARD_STEPS.length * 100} />
      <h1 className="headline">{w.titles[step]}</h1>
      {body}
      <a className="btn btn-ghost" href="#/home">
        {w.leave}
      </a>
    </div></>
  );
}
