import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "../../api/client";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, Field } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";

export function TextSheet({ receive, onClose }: { receive?: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const f = t.files;
  const signedIn = usePcReady();
  const textarea = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState("");
  const [sent, setSent] = useState(false);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const report = (error: unknown) => setFailure(error instanceof ApiError ? error.code === "no_user_session" ? f.nobodySignedIn : error.message : fill(t.error.failed, { code: "network" }));
  useEffect(() => {
    if (!receive || !signedIn) return;
    let current = true;
    api<{ text: string }>("/clipboard").then((value) => { if (current) setText(value.text); }, (error: unknown) => { if (current) report(error); });
    return () => { current = false; };
  }, [receive, signedIn]);
  useEffect(() => {
    if (!textarea.current) return;
    textarea.current.style.height = "auto";
    textarea.current.style.height = `${textarea.current.scrollHeight}px`;
  }, [text]);
  const send = async () => {
    setBusy(true); setFailure(null); setSent(false);
    try { await api("/clipboard", { method: "PUT", body: { text } }); setText(""); setSent(true); }
    catch (error) { report(error); } finally { setBusy(false); }
  };
  const paste = async () => {
    try { setText(await navigator.clipboard.readText()); setFailure(null); setSent(false); } catch { setFailure(f.pasteFailed); }
  };
  const copy = async () => {
    try { await navigator.clipboard.writeText(text); setCopied(true); } catch { setFailure(f.copyFailed); }
  };
  return <Sheet title={receive ? f.clipboard : f.sendText} onClose={onClose}>
    {(!signedIn || failure) && <Alert tone="danger">{!signedIn ? f.nobodySignedIn : failure}</Alert>}
    <Field label={receive ? f.textFromPc : f.textToSend}><textarea ref={textarea} className="input" rows={4} readOnly={receive} value={text} onChange={(event) => { setText(event.target.value); setSent(false); }} /></Field>
    {receive ? <Button disabled={!signedIn} onClick={() => void copy()}>{copied ? f.copied : f.copy}</Button> : <><Button onClick={() => void paste()}>{f.paste}</Button><Button variant="primary" disabled={!signedIn || !text || busy} onClick={() => void send()}>{f.sendToPc}</Button>{sent && <p className="meta" role="status" data-testid="clipboard-sent">{f.sentToPc}</p>}</>}
  </Sheet>;
}
