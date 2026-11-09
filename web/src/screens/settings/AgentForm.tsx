import { SettingsHeader } from "./SettingsHeader";
import { Button, Disclosure } from "../../ui/primitives";
import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmDialog } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { ClaudeLogin } from "./ClaudeLogin";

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

export function toDefinition(draft: Definition, rows: EnvRow[]): Definition {
  const env = toEnv(rows);
  return {
    name: draft.name,
    host: draft.host,
    start: draft.start,
    ...(draft.workingDir ? { workingDir: draft.workingDir } : {}),
    ...(draft.attachmentFolder ? { attachmentFolder: draft.attachmentFolder } : {}),
    ...(draft.reasoningParameter ? { reasoningParameter: draft.reasoningParameter } : {}),
    ...(Object.keys(env).length ? { localModelEnv: env } : {}),
    // Set on the topology screen; the form must carry them through or a save would clear them.
    ...(draft.host === "pc" && draft.computerId ? { computerId: draft.computerId } : {}),
    ...(draft.engineId ? { engineId: draft.engineId } : {}),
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
    <section className="settings-stack" role="group" aria-label={f.env}>
      <h2 className="section-title">{f.env}</h2>
      <p className="meta">{f.envHelp}</p>
      {rows.map((row, index) => {
        const key = row.key.trim();
        const n = String(index + 1);
        return (
          <div className="settings-stack" key={index}>
            <label className="field">
              {fill(f.envName, { n })}
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={row.key} onChange={(e) => setRow(index, { key: e.target.value })} />
            </label>
            <label className="field">
              {key ? fill(f.envValue, { name: key }) : fill(f.envValueEmpty, { n })}
              <input className="input mono"
                type={row.saved || isSecret(row.key) ? "password" : "text"}
                autoComplete="off"
                spellCheck={false}
                autoCapitalize="off"
                placeholder={row.saved ? f.envSaved : undefined}
                value={row.value}
                onChange={(e) => setRow(index, { value: e.target.value })}
              />
            </label>
            <Button
              type="button"

              aria-label={fill(f.envRemove, { name: key || n })}
              onClick={() => setRows((current) => current.filter((_, position) => position !== index))}
            >
              {t.engines.remove}
            </Button>
          </div>
        );
      })}
      <Button type="button" onClick={() => setRows((current) => [...current, { key: "", value: "", saved: false }])}>
        {f.envAdd}
      </Button>
    </section>
  );
}

export function AgentForm({ agent, onDone, embedded = false }: { agent: Agent | null; onDone: () => void; embedded?: boolean }) {
  const { t } = useI18n();
  const f = t.agents.form;
  const optional = <span className="meta">({t.engines.form.optional})</span>;
  const [draft, setDraft] = useState<Definition>(agent ?? BLANK);
  const [selectedHost, setSelectedHost] = useState<Definition["host"] | null>(null);
  const [rows, setRows] = useState<EnvRow[]>(() => toRows(agent?.localModelEnv));
  const [templates, setTemplates] = useState<Definition[]>([]);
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
    <>
      {!embedded && <SettingsHeader title={agent ? f.editTitle : f.newTitle} onBack={onDone} />}
      <div className={embedded ? "settings-stack" : "page settings-page"}>
                {!agent && templates.length > 0 && (
          <div className="settings-templates" role="group" aria-label={f.templates}>
            <span className="meta">{f.templates}</span>
            {templates.map((template) => (
              <Button
                key={template.name}
                type="button"
                onClick={() => {
                  setDraft({ ...template, host: selectedHost ?? template.host });
                  setRows(toRows(template.localModelEnv));
                }}
              >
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
            <select className="input" value={draft.host} onChange={(e) => {
              const host = e.target.value as Definition["host"];
              setSelectedHost(host);
              set({ host });
            }}>
              <option value="pc">{t.pc}</option>
              <option value="pi">{t.pi}</option>
            </select>
          </label>
          <div className="alert">
            <p>{f.noAsking}</p>
            <p>{draft.host === "pc" ? f.rightsPc : f.rightsPi}</p>
          </div>
          {draft.start.includes("claude") && <ClaudeLogin key={draft.host} host={draft.host} />}
          <Disclosure summary={t.agents.form.advanced}>
            <label className="field">
              {f.command}
              <textarea className="input mono" required rows={2} spellCheck={false} autoCapitalize="off" value={draft.start} onChange={(e) => set({ start: e.target.value })} />
            </label>

            <label className="field">
              {f.workingDir} {optional}
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.workingDir ?? ""} onChange={(e) => set({ workingDir: e.target.value })} />
            </label>
            <label className="field">
              {f.attachmentFolder} {optional}
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.attachmentFolder ?? ""} onChange={(e) => set({ attachmentFolder: e.target.value })} />
            </label>
            <label className="field">
              {f.reasoningParameter} {optional}
              <input className="input mono" spellCheck={false} autoCapitalize="off" value={draft.reasoningParameter ?? ""} onChange={(e) => set({ reasoningParameter: e.target.value })} />
            </label>
            <EnvEditor rows={rows} setRows={setRows} />
          </Disclosure>
          <Button type="button" disabled={testing || !draft.start.trim() || !draft.name.trim()} onClick={() => void test()}>
            {testing ? f.testing : f.test}
          </Button>
          {result?.ok && (
            <div className="alert" data-testid="test-result">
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
            <div className="code-block"><pre className="mono" data-testid="test-output">
              {result.output}
            </pre></div>
          )}
          <Button type="submit" variant="primary" block>
            {t.save}
          </Button>
        </form>
        {confirming && (
          <ConfirmDialog title={f.confirmTitle} confirmLabel={t.save} onCancel={() => setConfirming(false)} onConfirm={() => void save(true)}>
            <p>{fill(f.confirmBody, { host: draft.host === "pc" ? t.pc : t.pi })}</p>
            <div className="code-block"><pre className="mono">{draft.start}</pre></div>
            {definition.localModelEnv && (
              <p className="meta">
                {f.confirmEnv} {Object.keys(definition.localModelEnv).join(", ")}
              </p>
            )}
          </ConfirmDialog>
        )}
      </div></>
  );
}
