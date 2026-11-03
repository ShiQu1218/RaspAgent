import { Button, ScreenHeader, Disclosure } from "../../ui/primitives";
import { useDrawerButton } from "../../app/Shell";
import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";

type Definition = components["schemas"]["EngineDefinition"];
type Engine = components["schemas"]["Engine"];

const BLANK: Definition = { name: "", host: "pc", type: "openai-api", start: "" };

function clean(definition: Definition): Definition {
  return {
    name: definition.name,
    host: definition.host,
    type: definition.type,
    start: definition.start,
    ...(definition.stop ? { stop: definition.stop } : {}),
    ...(definition.healthUrl ? { healthUrl: definition.healthUrl } : {}),
    ...(definition.apiBase ? { apiBase: definition.apiBase } : {}),
    ...(definition.workingDir ? { workingDir: definition.workingDir } : {}),
    ...(definition.modelsCommand ? { modelsCommand: definition.modelsCommand } : {}),
    ...(definition.loadCommand ? { loadCommand: definition.loadCommand } : {}),
    ...(definition.contextLength ? { contextLength: definition.contextLength } : {}),
  };
}

export function EngineForm({ engine, onDone }: { engine: Engine | null; onDone: () => void }) {
  const menuButton = useDrawerButton();
  const { t } = useI18n();
  const f = t.engines.form;
  const [draft, setDraft] = useState<Definition>(engine ?? BLANK);
  const [templates, setTemplates] = useState<Definition[]>([]);
  const [confirming, setConfirming] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  useEffect(() => {
    if (engine) return;
    api<Definition[]>("/engines/templates").then(setTemplates, () => setTemplates([]));
  }, [engine]);

  const set = (patch: Partial<Definition>) => setDraft((current) => ({ ...current, ...patch }));
  const commandChanged =
    !engine ||
    (["start", "stop", "modelsCommand", "loadCommand"] as const).some((field) => (engine[field] ?? "") !== (draft[field] ?? ""));

  const save = async (confirmed: boolean) => {
    setConfirming(false);
    setFailure(null);
    try {
      const body = { ...clean(draft), confirmed };
      await (engine
        ? api<Engine>(`/engines/${encodeURIComponent(engine.id)}`, { method: "PUT", body })
        : api<Engine>("/engines", { method: "POST", body }));
      onDone();
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (commandChanged) setConfirming(true);
    else void save(false);
  };

  return (
    <>
      <ScreenHeader menuButton={menuButton} />
      <div className="page settings-page">
        <h1 className="headline">{engine ? f.editTitle : f.newTitle}</h1>
        {!engine && templates.length > 0 && (
          <div className="settings-actions" role="group" aria-label={f.templates}>
            <span className="meta">{f.templates}</span>
            {templates.map((template) => (
              <Button key={template.name} type="button" onClick={() => setDraft(template)}>
                {template.name}
              </Button>
            ))}
          </div>
        )}
        <form className="settings-stack" onSubmit={submit}>
          <label className="field">
            {f.name}
            <input className="input" required maxLength={64} value={draft.name} onChange={(e) => set({ name: e.target.value })} />
          </label>
          <label className="field">
            {f.host}
            <select className="input" value={draft.host} onChange={(e) => set({ host: e.target.value as Definition["host"] })}>
              <option value="pc">{f.hostPc}</option>
              <option value="pi">{f.hostPi}</option>
            </select>
          </label>
          <Disclosure summary={t.agents.form.advanced}>
            <label className="field">
              {f.start}
              <textarea className="input mono"
                required
                rows={2}
                spellCheck={false}
                autoCapitalize="off"
                value={draft.start}
                onChange={(e) => set({ start: e.target.value })}
              />
            </label>
            <label className="field">
              {f.stop} <span className="meta">({f.optional})</span>
              <input className="input mono"
                spellCheck={false}
                autoCapitalize="off"
                value={draft.stop ?? ""}
                onChange={(e) => set({ stop: e.target.value })}
              />
            </label>
            <label className="field">
              {f.health}
              <input className="input mono" required inputMode="url" spellCheck={false} autoCapitalize="off" value={draft.healthUrl ?? ""} onChange={(e) => set({ healthUrl: e.target.value })} />
            </label>
            <label className="field">
              {f.apiBase}
              <input className="input mono" required inputMode="url" spellCheck={false} autoCapitalize="off" value={draft.apiBase ?? ""} onChange={(e) => set({ apiBase: e.target.value })} />
            </label>

            <label className="field">
              {f.workingDir} <span className="meta">({f.optional})</span>
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.workingDir ?? ""} onChange={(e) => set({ workingDir: e.target.value })} />
            </label>
            <label className="field">
              {f.modelsCommand} <span className="meta">({f.optional})</span>
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.modelsCommand ?? ""} onChange={(e) => set({ modelsCommand: e.target.value })} />
            </label>
            <label className="field">
              {f.loadCommand} <span className="meta">({f.optional})</span>
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.loadCommand ?? ""} onChange={(e) => set({ loadCommand: e.target.value })} />
            </label>
            <label className="field">
              {f.contextLength} <span className="meta">({f.optional})</span>
              <input className="input"
                type="number"
                min={1}
                inputMode="numeric"
                value={draft.contextLength ?? ""}
                onChange={(e) => set({ contextLength: e.target.value ? Number(e.target.value) : undefined })}
              />
            </label>
          </Disclosure>
          {failure && (
            <p role="alert" className="alert">
              {failure}
            </p>
          )}
          <div className="settings-actions">
            <Button type="button" onClick={onDone}>
              {f.back}
            </Button>
            <Button type="submit" variant="primary">
              {t.save}
            </Button>
          </div>
        </form>
        {confirming && (
          <ConfirmDialog
            title={f.confirmTitle}
            confirmLabel={t.save}
            onCancel={() => setConfirming(false)}
            onConfirm={() => void save(true)}
          >
            <p>{fill(f.confirmBody, { host: draft.host === "pc" ? f.hostPc : f.hostPi })}</p>
            <div className="code-block"><pre className="mono">{draft.start}</pre></div>
            {draft.stop && <div className="code-block"><pre className="mono">{draft.stop}</pre></div>}
            {draft.modelsCommand && <div className="code-block"><pre className="mono">{draft.modelsCommand}</pre></div>}
            {draft.loadCommand && <div className="code-block"><pre className="mono">{draft.loadCommand}</pre></div>}
          </ConfirmDialog>
        )}
      </div></>
  );
}
