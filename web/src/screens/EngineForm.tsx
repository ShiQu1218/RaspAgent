import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmDialog } from "../app/ConfirmAction";
import { fill, useI18n } from "../i18n";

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
  const { t } = useI18n();
  const f = t.engines.form;
  const [draft, setDraft] = useState<Definition>(engine ?? BLANK);
  const [templates, setTemplates] = useState<Definition[]>([]);
  const [confirming, setConfirming] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [advanced, setAdvanced] = useState(false);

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
    <main className="screen">
      <h1 className="screen-title">{engine ? f.editTitle : f.newTitle}</h1>
      {!engine && templates.length > 0 && (
        <div className="template-row" role="group" aria-label={f.templates}>
          <span className="muted">{f.templates}</span>
          {templates.map((template) => (
            <button key={template.name} type="button" className="chip" onClick={() => setDraft(template)}>
              {template.name}
            </button>
          ))}
        </div>
      )}
      <form className="form" onSubmit={submit}>
        <label>
          {f.name}
          <input required maxLength={64} value={draft.name} onChange={(e) => set({ name: e.target.value })} />
        </label>
        <label>
          {f.host}
          <select value={draft.host} onChange={(e) => set({ host: e.target.value as Definition["host"] })}>
            <option value="pc">{f.hostPc}</option>
            <option value="pi">{f.hostPi}</option>
          </select>
        </label>
        <label>
          {f.start}
          <textarea
            required
            rows={2}
            spellCheck={false}
            autoCapitalize="off"
            value={draft.start}
            onChange={(e) => set({ start: e.target.value })}
          />
        </label>
        <label>
          {f.stop} <span className="muted">({f.optional})</span>
          <input
            spellCheck={false}
            autoCapitalize="off"
            value={draft.stop ?? ""}
            onChange={(e) => set({ stop: e.target.value })}
          />
        </label>
        <label>
          {f.health}
          <input required inputMode="url" spellCheck={false} autoCapitalize="off" value={draft.healthUrl ?? ""} onChange={(e) => set({ healthUrl: e.target.value })} />
        </label>
        <label>
          {f.apiBase}
          <input required inputMode="url" spellCheck={false} autoCapitalize="off" value={draft.apiBase ?? ""} onChange={(e) => set({ apiBase: e.target.value })} />
        </label>
        <button type="button" className="text-action disclosure" aria-expanded={advanced} onClick={() => setAdvanced(!advanced)}>
          {t.agents.form.advanced}
        </button>
        {advanced && (
          <>
            <label>
              {f.workingDir} <span className="muted">({f.optional})</span>
              <input spellCheck={false} autoCapitalize="off" value={draft.workingDir ?? ""} onChange={(e) => set({ workingDir: e.target.value })} />
            </label>
            <label>
              {f.modelsCommand} <span className="muted">({f.optional})</span>
              <input spellCheck={false} autoCapitalize="off" value={draft.modelsCommand ?? ""} onChange={(e) => set({ modelsCommand: e.target.value })} />
            </label>
            <label>
              {f.loadCommand} <span className="muted">({f.optional})</span>
              <input spellCheck={false} autoCapitalize="off" value={draft.loadCommand ?? ""} onChange={(e) => set({ loadCommand: e.target.value })} />
            </label>
            <label>
              {f.contextLength} <span className="muted">({f.optional})</span>
              <input
                type="number"
                min={1}
                inputMode="numeric"
                value={draft.contextLength ?? ""}
                onChange={(e) => set({ contextLength: e.target.value ? Number(e.target.value) : undefined })}
              />
            </label>
          </>
        )}
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        <div className="form-actions">
          <button type="button" className="button" onClick={onDone}>
            {f.back}
          </button>
          <button type="submit" className="button primary">
            {t.save}
          </button>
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
          <pre className="command">{draft.start}</pre>
          {draft.stop && <pre className="command">{draft.stop}</pre>}
          {draft.modelsCommand && <pre className="command">{draft.modelsCommand}</pre>}
          {draft.loadCommand && <pre className="command">{draft.loadCommand}</pre>}
        </ConfirmDialog>
      )}
    </main>
  );
}
