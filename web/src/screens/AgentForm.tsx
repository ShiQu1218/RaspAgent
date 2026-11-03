import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmDialog } from "../app/ConfirmAction";
import { fill, useI18n } from "../i18n";

type Schemas = components["schemas"];
type Definition = Schemas["AgentDefinition"];
type Agent = Schemas["Agent"];
interface EnvRow {
  key: string;
  value: string;
  saved: boolean;
}

const BLANK: Definition = { name: "", host: "pc", start: "" };
const SAVED_SECRET = "[set]";

// Must match the Hub's agents.SecretKey, which decides what it redacts.
const isSecret = (key: string) => /token|password|authorization|api_?key|secret/i.test(key);

const toRows = (env: Definition["localModelEnv"]): EnvRow[] =>
  Object.entries(env ?? {}).map(([key, value]) =>
    value === SAVED_SECRET ? { key, value: "", saved: true } : { key, value, saved: false },
  );

function toEnv(rows: EnvRow[]): Record<string, string> {
  return Object.fromEntries(
    rows.filter((row) => row.key.trim()).map((row) => [row.key.trim(), row.saved && !row.value ? SAVED_SECRET : row.value]),
  );
}

function toDefinition(draft: Definition, rows: EnvRow[]): Definition {
  const env = toEnv(rows);
  return {
    name: draft.name,
    host: draft.host,
    start: draft.start,
    ...(draft.workingDir ? { workingDir: draft.workingDir } : {}),
    ...(draft.attachmentFolder ? { attachmentFolder: draft.attachmentFolder } : {}),
    ...(draft.reasoningParameter ? { reasoningParameter: draft.reasoningParameter } : {}),
    ...(Object.keys(env).length ? { localModelEnv: env } : {}),
  };
}

const sameEnv = (a: Record<string, string> = {}, b: Record<string, string> = {}) =>
  JSON.stringify(Object.entries(a).sort()) === JSON.stringify(Object.entries(b).sort());

function EnvEditor({ rows, setRows }: { rows: EnvRow[]; setRows: (change: (current: EnvRow[]) => EnvRow[]) => void }) {
  const { t } = useI18n();
  const f = t.agents.form;
  const setRow = (index: number, patch: Partial<EnvRow>) =>
    setRows((current) => current.map((row, position) => (position === index ? { ...row, ...patch } : row)));
  return (
    <fieldset className="env">
      <legend>{f.env}</legend>
      <p className="muted">{f.envHelp}</p>
      {rows.map((row, index) => {
        const key = row.key.trim();
        const n = String(index + 1);
        return (
          <div className="env-row" key={index}>
            <label>
              {fill(f.envName, { n })}
              <input spellCheck={false} autoCapitalize="off" value={row.key} onChange={(e) => setRow(index, { key: e.target.value })} />
            </label>
            <label>
              {key ? fill(f.envValue, { name: key }) : fill(f.envValueEmpty, { n })}
              <input
                type={row.saved || isSecret(row.key) ? "password" : "text"}
                autoComplete="off"
                spellCheck={false}
                autoCapitalize="off"
                placeholder={row.saved ? f.envSaved : undefined}
                value={row.value}
                onChange={(e) => setRow(index, { value: e.target.value })}
              />
            </label>
            <button
              type="button"
              className="text-action"
              aria-label={fill(f.envRemove, { name: key || n })}
              onClick={() => setRows((current) => current.filter((_, position) => position !== index))}
            >
              {t.engines.remove}
            </button>
          </div>
        );
      })}
      <button type="button" className="button compact" onClick={() => setRows((current) => [...current, { key: "", value: "", saved: false }])}>
        {f.envAdd}
      </button>
    </fieldset>
  );
}

export function AgentForm({ agent, onDone }: { agent: Agent | null; onDone: () => void }) {
  const { t } = useI18n();
  const f = t.agents.form;
  const optional = <span className="muted">({t.engines.form.optional})</span>;
  const [draft, setDraft] = useState<Definition>(agent ?? BLANK);
  const [rows, setRows] = useState<EnvRow[]>(() => toRows(agent?.localModelEnv));
  const [templates, setTemplates] = useState<Definition[]>([]);
  const [advanced, setAdvanced] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [result, setResult] = useState<Schemas["AgentTestResult"] | null>(null);
  const [testing, setTesting] = useState(false);

  useEffect(() => {
    if (agent) return;
    api<Definition[]>("/agents/templates").then(setTemplates, () => setTemplates([]));
  }, [agent]);

  const set = (patch: Partial<Definition>) => setDraft((current) => ({ ...current, ...patch }));
  const definition = toDefinition(draft, rows);
  const needsConfirm =
    !agent ||
    agent.start !== definition.start ||
    agent.host !== definition.host ||
    !sameEnv(agent.localModelEnv, definition.localModelEnv);
  const message = (error: unknown) => (error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));

  const save = async (confirmed: boolean) => {
    setConfirming(false);
    setFailure(null);
    try {
      const body = { ...definition, confirmed };
      await (agent
        ? api<Agent>(`/agents/${encodeURIComponent(agent.id)}`, { method: "PUT", body })
        : api<Agent>("/agents", { method: "POST", body }));
      onDone();
    } catch (error) {
      setFailure(message(error));
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (needsConfirm) setConfirming(true);
    else void save(false);
  };

  const test = async () => {
    setTesting(true);
    setFailure(null);
    setResult(null);
    try {
      const outcome = await api<Schemas["AgentTestResult"]>("/agents/test", {
        method: "POST",
        body: { ...definition, confirmed: true },
      });
      setResult(outcome);
      if (!outcome.ok) setFailure(outcome.error ?? f.testFailed);
    } catch (error) {
      setFailure(message(error));
    } finally {
      setTesting(false);
    }
  };

  return (
    <main className="screen">
      <h1 className="screen-title">{agent ? f.editTitle : f.newTitle}</h1>
      {!agent && templates.length > 0 && (
        <div className="template-row" role="group" aria-label={f.templates}>
          <span className="muted">{f.templates}</span>
          {templates.map((template) => (
            <button
              key={template.name}
              type="button"
              className="chip"
              onClick={() => {
                setDraft(template);
                setRows(toRows(template.localModelEnv));
              }}
            >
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
          {f.command}
          <textarea required rows={2} spellCheck={false} autoCapitalize="off" value={draft.start} onChange={(e) => set({ start: e.target.value })} />
        </label>
        <label>
          {f.host}
          <select value={draft.host} onChange={(e) => set({ host: e.target.value as Definition["host"] })}>
            <option value="pc">{t.pc}</option>
            <option value="pi">{t.pi}</option>
          </select>
        </label>
        <div className="note">
          <p>{f.noAsking}</p>
          <p>{draft.host === "pc" ? f.rightsPc : f.rightsPi}</p>
        </div>
        <button type="button" className="text-action disclosure" aria-expanded={advanced} onClick={() => setAdvanced(!advanced)}>
          {f.advanced}
        </button>
        {advanced && (
          <>
            <label>
              {f.workingDir} {optional}
              <input spellCheck={false} autoCapitalize="off" value={draft.workingDir ?? ""} onChange={(e) => set({ workingDir: e.target.value })} />
            </label>
            <label>
              {f.attachmentFolder} {optional}
              <input spellCheck={false} autoCapitalize="off" value={draft.attachmentFolder ?? ""} onChange={(e) => set({ attachmentFolder: e.target.value })} />
            </label>
            <label>
              {f.reasoningParameter} {optional}
              <input spellCheck={false} autoCapitalize="off" value={draft.reasoningParameter ?? ""} onChange={(e) => set({ reasoningParameter: e.target.value })} />
            </label>
            <EnvEditor rows={rows} setRows={setRows} />
          </>
        )}
        <button type="button" className="button" disabled={testing || !draft.start.trim() || !draft.name.trim()} onClick={() => void test()}>
          {testing ? f.testing : f.test}
        </button>
        {result?.ok && (
          <div className="note" data-testid="test-result">
            <p>
              {result.agentName} {result.agentVersion}
            </p>
            <p>{fill(f.testCommands, { count: String(result.commandCount ?? 0) })}</p>
            {(result.configOptions?.length ?? 0) > 0 && <p>{result.configOptions!.map((option) => option.name).join(", ")}</p>}
          </div>
        )}
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {result && !result.ok && result.output && (
          <pre className="logs" data-testid="test-output">
            {result.output}
          </pre>
        )}
        <div className="form-actions">
          <button type="button" className="button" onClick={onDone}>
            {t.engines.form.back}
          </button>
          <button type="submit" className="button primary">
            {t.save}
          </button>
        </div>
      </form>
      {confirming && (
        <ConfirmDialog title={f.confirmTitle} confirmLabel={t.save} onCancel={() => setConfirming(false)} onConfirm={() => void save(true)}>
          <p>{fill(f.confirmBody, { host: draft.host === "pc" ? t.pc : t.pi })}</p>
          <pre className="command">{draft.start}</pre>
          {definition.localModelEnv && (
            <p className="muted">
              {f.confirmEnv} {Object.keys(definition.localModelEnv).join(", ")}
            </p>
          )}
        </ConfirmDialog>
      )}
    </main>
  );
}
