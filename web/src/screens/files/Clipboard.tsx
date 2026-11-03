import { useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";

type ClipboardText = components["schemas"]["ClipboardText"];

export function Clipboard({ onBack }: { onBack: () => void }) {
  const { t } = useI18n();
  const f = t.files;
  // The helper in the signed-in session does this work, so a PC with nobody signed in cannot.
  const signedIn = usePcReady();
  const [outgoing, setOutgoing] = useState("");
  const [incoming, setIncoming] = useState<string | null>(null);
  const [sent, setSent] = useState(false);
  const [copied, setCopied] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const report = (error: unknown) => {
    if (error instanceof ApiError && error.code === "no_user_session") setFailure(f.nobodySignedIn);
    else setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
  };

  const send = async () => {
    setFailure(null);
    setSent(false);
    try {
      await api("/clipboard", { method: "PUT", body: { text: outgoing } });
      setOutgoing("");
      setSent(true);
    } catch (error) {
      report(error);
    }
  };

  const read = async () => {
    setFailure(null);
    setCopied(false);
    try {
      setIncoming((await api<ClipboardText>("/clipboard")).text);
    } catch (error) {
      report(error);
    }
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(incoming ?? "");
      setCopied(true);
    } catch {
      setFailure(f.copyFailed);
    }
  };

  const shown = signedIn ? failure : f.nobodySignedIn;
  return (
    <main className="screen">
      <div className="screen-head">
        <h1 className="screen-title">{f.clipboard}</h1>
        <button type="button" className="text-button" onClick={onBack}>
          {f.back}
        </button>
      </div>
      <p className="muted">{f.clipboardNote}</p>
      {shown && (
        <p role="alert" className="alert">
          {shown}
        </p>
      )}
      <div className="form">
        <label>
          {f.textToSend}
          <textarea rows={4} value={outgoing} onChange={(e) => setOutgoing(e.target.value)} />
        </label>
        <button type="button" className="button primary" disabled={!signedIn || !outgoing} onClick={() => void send()}>
          {f.sendToPc}
        </button>
        {sent && (
          <p className="success" role="status" data-testid="clipboard-sent">
            {f.sentToPc}
          </p>
        )}
        <button type="button" className="button" disabled={!signedIn} onClick={() => void read()}>
          {f.readPc}
        </button>
        {incoming !== null && (
          <>
            <label>
              {f.textFromPc}
              <textarea rows={4} readOnly value={incoming} />
            </label>
            <button type="button" className="button" onClick={() => void copy()}>
              {copied ? f.copied : f.copyToPhone}
            </button>
          </>
        )}
      </div>
    </main>
  );
}
