import { apiUrl } from "../../api/client";
import { SettingsHeader } from "./SettingsHeader";
import { useState, type ChangeEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { Button } from "../../ui/primitives";
type Schemas = components["schemas"];
function parseBundle(text: string): Record<string, unknown> | null {
  try {
    const value = JSON.parse(text) as unknown;
    if (typeof value !== "object" || value === null) return null;
    const bundle = value as Record<string, unknown>;
    return Array.isArray(bundle.agents) || Array.isArray(bundle.engines) ? bundle : null;
  } catch {
    return null;
  }
}

function saveFile(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  URL.revokeObjectURL(url);
}

export function Backup() {
  const { t } = useI18n();
  const a = t.agents;
  const [failure, setFailure] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);
  const [imported, setImported] = useState<Schemas["ImportResult"] | null>(null);
  const act = async (fn: () => Promise<void>) => {
    setFailure(null);
    try { await fn(); } catch (e) { setFailure(e instanceof Error ? e.message : t.error.unreachable); }
  };
  const download = () =>
    act(async () => {
      setExporting(false);
      const response = await fetch(apiUrl("/settings/export"));
      if (!response.ok) throw new ApiError(`http_${response.status}`, fill(t.error.failed, { code: String(response.status) }));
      saveFile(await response.blob(), "raspagent-setup.json");
    });

  const importFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setImported(null);
    void act(async () => {
      const bundle = parseBundle(await file.text());
      if (!bundle) {
        setFailure(fill(a.importInvalid, { product: t.product }));
        return;
      }
      setImported(await api<Schemas["ImportResult"]>("/settings/import", { method: "POST", body: bundle }));

    });
  };

  return <><SettingsHeader title={t.settings.sections.backup} /><div className="page settings-page">
    {failure && <p className="alert" role="alert">{failure}</p>}
    <section className="settings-stack">
      <h2 className="section-title">{a.shareTitle}</h2>
      <p className="meta">{a.shareBody}</p>
      <div className="settings-actions">
        <Button type="button" onClick={() => setExporting(true)}>
          {a.export}
        </Button>
        <label className="field">
          {a.import}
          <input type="file" className="input" accept="application/json,.json" onChange={importFile} />
        </label>
      </div>
      {imported && (
        <div className="alert" data-testid="import-result">
          <p>{fill(a.importDone, { agents: String(imported.agents), engines: String(imported.engines) })}</p>
          {imported.valuesToReenter.length > 0 && (
            <>
              <p>{a.reenter}</p>
              <ul>
                {imported.valuesToReenter.map((value) => (
                  <li key={value}>{value}</li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </section>
    {exporting && (
      <ConfirmDialog title={a.exportTitle} confirmLabel={a.export} onCancel={() => setExporting(false)} onConfirm={() => void download()}>
        <p>{a.exportBody}</p>
      </ConfirmDialog>
    )}
  </div></>;
}
