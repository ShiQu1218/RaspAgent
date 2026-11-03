import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction } from "../app/ConfirmAction";
import { SetupTabs } from "../app/SetupTabs";
import { fill, useI18n } from "../i18n";
import { PolicyEditor } from "./PolicyEditor";

type Schemas = components["schemas"];
type AiClient = Schemas["AiClient"];

const setupCommand = (token: string) =>
  `claude mcp add --transport http raspberry-agent ${location.origin}/mcp --header "Authorization: Bearer ${token}"`;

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
    <section className="prompt-card" data-testid="new-token">
      <strong>{fill(a.tokenTitle, { name: created.name })}</strong>
      <p>{a.tokenOnce}</p>
      <pre className="command">{created.token}</pre>
      <button type="button" className="button" onClick={() => void copy("token", created.token)}>
        {copied === "token" ? t.files.copied : a.copy}
      </button>
      <p>{a.setupHelp}</p>
      <pre className="command">{command}</pre>
      <button type="button" className="button" onClick={() => void copy("command", command)}>
        {copied === "command" ? t.files.copied : a.copyCommand}
      </button>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <button type="button" className="text-action" onClick={onDone}>
        {a.tokenDone}
      </button>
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
    <main className="screen">
      <SetupTabs current="ai" />
      <h1 className="screen-title">{a.title}</h1>
      <p className="muted">{a.intro}</p>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {created && <NewToken created={created} onDone={() => setCreated(null)} />}
      <form className="form" onSubmit={(event) => void create(event)}>
        <label>
          {a.newName}
          <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <button type="submit" className="button primary" disabled={!name.trim()}>
          {a.create}
        </button>
      </form>
      {clients?.length === 0 && <p className="empty">{a.empty}</p>}
      <ul className="rows">
        {clients?.map((client) => (
          <li className="row" key={client.id} data-testid="ai-client-row">
            <strong>{client.name}</strong>
            <PolicyEditor
              clientId={client.id}
              clientName={client.name}
              policy={client.policy}
              onSaved={(policy) =>
                setClients((current) => current?.map((item) => (item.id === client.id ? { ...item, policy } : item)) ?? null)
              }
            />
            <ConfirmAction
              label={a.revoke}
              title={fill(a.revokeTitle, { name: client.name })}
              body={a.revokeBody}
              className="text-action"
              onConfirm={() => void revoke(client)}
            />
          </li>
        ))}
      </ul>
    </main>
  );
}
