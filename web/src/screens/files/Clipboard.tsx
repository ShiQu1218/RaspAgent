import { Alert, Button, Field } from "../../ui/primitives";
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
    <div>
      <p className="meta">{f.clipboardNote}</p>
      {shown && (
        <Alert tone="danger">{shown}</Alert>
      )}
      <div>
        <Field label={f.textToSend}>
          <textarea className="input" rows={4} value={outgoing} onChange={(e) => setOutgoing(e.target.value)} />
        </Field>
        <Button variant="primary" disabled={!signedIn || !outgoing} onClick={() => void send()}>
          {f.sendToPc}
        </Button>
        {sent && (
          <p className="meta" role="status" data-testid="clipboard-sent">
            {f.sentToPc}
          </p>
        )}
        <Button disabled={!signedIn} onClick={() => void read()}>
          {f.readPc}
        </Button>
        {incoming !== null && (
          <>
            <Field label={f.textFromPc}>
              <textarea className="input" rows={4} readOnly value={incoming} />
            </Field>
            <Button onClick={() => void copy()}>
              {copied ? f.copied : f.copyToPhone}
            </Button>
          </>
        )}
        <Button onClick={onBack}>{t.action.cancel}</Button>
      </div>
    </div>
  );
}
