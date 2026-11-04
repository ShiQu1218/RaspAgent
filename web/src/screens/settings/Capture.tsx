import { useEffect, useState } from "react";
import { api, selectedComputer } from "../../api/client";
import type { components } from "../../api/schema";
import { CapturePreview, type CaptureSettings } from "../../capture/CapturePreview";
import type { FrameState } from "../../capture/poll";
import { useI18n } from "../../i18n";
import { Alert, Button, ListGroup, ListRow } from "../../ui/primitives";
import { SettingsHeader } from "./SettingsHeader";
export function Capture() {
  const { t } = useI18n();
  const [settings, setSettings] = useState<CaptureSettings | null>(null);
  const [computers, setComputers] = useState<components["schemas"]["Computer"][]>([]);
  const [state, setState] = useState<FrameState>("disabled");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const check = async (computerId = settings?.computerId) => {
    try { const result = await api<{ state: FrameState }>("/capture/status", { computer: computerId }); setState(result.state); }
    catch { setError(t.error.unreachable); }
  };
  useEffect(() => { let current = true; api<CaptureSettings>("/settings/capture").then(value => { if (current) { setSettings(value); void check(value.computerId); } }, () => { if (current) setError(t.error.unreachable); }); void api<components["schemas"]["Computer"][]>("/computers").then(list => { if (current) setComputers(list); }, () => {}); return () => { current = false; }; }, []);
  const save = async (value: CaptureSettings) => {
    const previous = settings; setSettings(value); setBusy(true); setError(null);
    try { setSettings(await api<CaptureSettings>("/settings/capture", { method: "PUT", body: value })); await check(value.computerId); }
    catch { setSettings(previous); setError(t.error.unreachable); }
    finally { setBusy(false); }
  };
  return <><SettingsHeader title={t.settings.sections.capture} /><div className="page settings-page">
    <ListGroup><ListRow label={<label className="capture-switch"><input type="checkbox" role="switch" checked={settings?.enabled ?? false} disabled={!settings || busy} onChange={event => settings && void save({ ...settings, enabled: event.target.checked, computerId: settings.computerId ?? Number(selectedComputer()) })} />{t.capture.label}</label>} /></ListGroup>
    <p className="meta">{t.capture.warning}</p>
    {computers.length > 1 && <label className="capture-switch">{t.computers.select}<select className="input" aria-label={t.computers.select} disabled={!settings || busy} value={settings?.computerId ?? selectedComputer()} onChange={event => settings && void save({ ...settings, computerId: Number(event.target.value) })}>{computers.map(computer => <option key={computer.id} value={computer.id}>{new URL(computer.agentUrl).hostname} / {computer.mac}</option>)}</select></label>}
    {error && <Alert tone="danger">{error}</Alert>}
    <p role="status">{t.capture.states[state]}</p>
    <Button disabled={busy} onClick={() => void check()}>{t.capture.check}</Button>
    {(state === "no_device" || state === "stream_failed" || state === "no_signal") && <Alert>{t.capture.next[state]}</Alert>}
    {settings?.enabled && <CapturePreview computerId={settings.computerId} />}
  </div></>;
}
