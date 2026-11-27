import { useEffect, useState } from "react";
import { api, selectedComputer } from "../../api/client";
import type { components } from "../../api/schema";
import type { HidSettings, HidStatus } from "../../hid/HidControls";
import { useI18n } from "../../i18n";
import { Alert, Button, ListGroup, ListRow } from "../../ui/primitives";
import { SettingsHeader } from "./SettingsHeader";

export function Hid() {
  const { t } = useI18n();
  const [settings, setSettings] = useState<HidSettings | null>(null);
  const [computers, setComputers] = useState<components["schemas"]["Computer"][]>([]);
  const [state, setState] = useState<HidStatus["state"]>("disabled");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const check = async (computerId = settings?.computerId) => {
    try {
      const result = await api<HidStatus>("/hid/status", { computer: computerId });
      setState(result.state);
    } catch {
      setError(t.error.unreachable);
    }
  };

  useEffect(() => {
    let current = true;
    api<HidSettings>("/settings/hid").then(
      (value) => {
        if (current) {
          setSettings(value);
          void check(value.computerId);
        }
      },
      () => {
        if (current) setError(t.error.unreachable);
      },
    );
    void api<components["schemas"]["Computer"][]>("/computers").then(
      (list) => {
        if (current) setComputers(list);
      },
      () => {},
    );
    return () => {
      current = false;
    };
  }, []);

  const save = async (value: HidSettings) => {
    const previous = settings;
    setSettings(value);
    setBusy(true);
    setError(null);
    try {
      const updated = await api<HidSettings>("/settings/hid", { method: "PUT", body: value });
      setSettings(updated);
      await check(updated.computerId);
    } catch {
      setSettings(previous);
      setError(t.error.unreachable);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <SettingsHeader title={t.settings.sections.hid} />
      <div className="page settings-page">
        <ListGroup>
          <ListRow
            label={
              <label className="capture-switch">
                <input
                  type="checkbox"
                  role="switch"
                  checked={settings?.enabled ?? false}
                  disabled={!settings || busy}
                  onChange={(event) =>
                    settings &&
                    void save({
                      ...settings,
                      enabled: event.target.checked,
                      computerId: settings.computerId ?? Number(selectedComputer()),
                    })
                  }
                />
                {t.hid.label}
              </label>
            }
          />
          <ListRow
            label={
              <label className="capture-switch">
                <input
                  type="checkbox"
                  role="switch"
                  checked={settings?.allowMcp ?? false}
                  disabled={!settings || !settings.enabled || busy}
                  onChange={(event) =>
                    settings &&
                    void save({
                      ...settings,
                      allowMcp: event.target.checked,
                      computerId: settings.computerId ?? Number(selectedComputer()),
                    })
                  }
                />
                {t.hid.allowMcp}
              </label>
            }
          />
        </ListGroup>
        <p className="meta">{t.hid.warning}</p>
        <p className="meta">{t.hid.mcpWarning}</p>
        {computers.length > 1 && (
          <label className="capture-switch">
            {t.computers.select}
            <select
              className="input"
              aria-label={t.computers.select}
              disabled={!settings || busy}
              value={settings?.computerId ?? selectedComputer()}
              onChange={(event) =>
                settings && void save({ ...settings, computerId: Number(event.target.value) })
              }
            >
              {computers.map((computer) => (
                <option key={computer.id} value={computer.id}>
                  {new URL(computer.agentUrl).hostname} / {computer.mac}
                </option>
              ))}
            </select>
          </label>
        )}
        {error && <Alert tone="danger">{error}</Alert>}
        <p role="status">{t.hid.states[state]}</p>
        <Button disabled={busy} onClick={() => void check()}>
          {t.hid.check}
        </Button>
        {(state === "no_device" || state === "no_response" || state === "disconnected") && (
          <Alert>{t.hid.next[state]}</Alert>
        )}
      </div>
    </>
  );
}
