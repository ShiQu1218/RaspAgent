import { SettingsHeader } from "./SettingsHeader";
import { Button } from "../../ui/primitives";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, ApiError, selectedComputer } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { PolicyEditor } from "./PolicyEditor";

type Schemas = components["schemas"];
type AiClient = Schemas["AiClient"];

const setupCommand = (token: string) =>
  `claude mcp add --transport http raspagent ${location.origin}/mcp${selectedComputer() === "1" ? "" : `?computer=${encodeURIComponent(selectedComputer())}`} --header "Authorization: Bearer ${token}"`;

export function NewToken({ created, onDone }: { created: Schemas["AiClientCreated"]; onDone: () => void }) {
  const { t } = useI18n();
  const a = t.ai;
  const command = setupCommand(created.token);
  const [copied, setCopied] = useState<"token" | "command" | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const copy = async (which: "token" | "command", text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(which);
    } catch {
      setFailure(t.files.copyFailed);
    }
  };

  return (
    <section className="settings-stack" data-testid="new-token">
      <strong>{fill(a.tokenTitle, { name: created.name })}</strong>
      <p>{a.tokenOnce}</p>
      <div className="code-block"><pre className="mono">{created.token}</pre></div>
      <Button type="button" onClick={() => void copy("token", created.token)}>
        {copied === "token" ? t.files.copied : a.copy}
      </Button>
      <p>{a.setupHelp}</p>
      <div className="code-block"><pre className="mono">{command}</pre></div>
      <Button type="button" onClick={() => void copy("command", command)}>
        {copied === "command" ? t.files.copied : a.copyCommand}
      </Button>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <Button type="button" onClick={onDone}>
        {a.tokenDone}
      </Button>
    </section>
  );
}

export function AIClients() {
  const { t } = useI18n();
  const a = t.ai;
  const [clients, setClients] = useState<AiClient[] | null>(null);
  const [name, setName] = useState("");
  const [created, setCreated] = useState<Schemas["AiClientCreated"] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const report = useCallback(
    (error: unknown) => setFailure(error instanceof ApiError ? error.message : t.error.unreachable),
    [t],
  );
  const load = useCallback(() => api<AiClient[]>("/ai-clients").then(setClients, report), [report]);

  useEffect(() => {
    void load();
  }, [load]);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setFailure(null);
    try {
      setCreated(await api<Schemas["AiClientCreated"]>("/ai-clients", { method: "POST", body: { name: name.trim() } }));
      setName("");
      await load();
    } catch (error) {
      report(error);
    }
  };

  const revoke = async (client: AiClient) => {
    setFailure(null);
    try {
      await api(`/ai-clients/${encodeURIComponent(client.id)}`, { method: "DELETE" });
      await load();
    } catch (error) {
      report(error);
    }
  };

  return (
    <>
      <SettingsHeader title={a.title} />
      <div className="page settings-page">
        <p className="meta">{a.intro}</p>
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {created && <NewToken created={created} onDone={() => setCreated(null)} />}
        <form className="settings-stack" onSubmit={(event) => void create(event)}>
          <label className="field">
            {a.newName}
            <input className="input" required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <Button type="submit" variant="primary" disabled={!name.trim()}>
            {a.create}
          </Button>
        </form>
        {clients?.length === 0 && <p className="meta">{a.empty}</p>}
        <ul className="list-group">
          {clients?.map((client) => (
            <li className="list-row settings-stack" key={client.id} data-testid="ai-client-row">
              <strong>{client.name}</strong>
              <PolicyEditor
                subject={client.name}
                policy={client.policy}
                save={(draft) => api<AiClient["policy"]>(`/ai-clients/${encodeURIComponent(client.id)}/policy`, { method: "PUT", body: draft })}
                onSaved={(policy) =>
                  setClients((current) => current?.map((item) => (item.id === client.id ? { ...item, policy } : item)) ?? null)
                }
              />
              <ConfirmAction
                label={a.revoke}
                title={fill(a.revokeTitle, { name: client.name })}
                body={a.revokeBody}
                onConfirm={() => void revoke(client)}
              />
            </li>
          ))}
        </ul>
      </div></>
  );
}
