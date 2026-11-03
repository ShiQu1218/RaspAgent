import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction } from "../app/ConfirmAction";
import { usePcReady } from "../app/LiveStatus";
import { SetupTabs } from "../app/SetupTabs";
import { fill, useI18n } from "../i18n";

type Share = components["schemas"]["Share"];

export function Shares() {
  const { t } = useI18n();
  const s = t.shares;
  const pcReady = usePcReady();
  const [shares, setShares] = useState<Share[] | null>(null);
  const [name, setName] = useState("");
  const [path, setPath] = useState("");
  const [failure, setFailure] = useState<string | null>(null);

  const report = (error: unknown) => setFailure(error instanceof ApiError ? error.message : t.error.unreachable);

  useEffect(() => {
    if (!pcReady) return;
    api<Share[]>("/shares").then(setShares, (error: unknown) =>
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable),
    );
  }, [pcReady, t]);

  const save = async (next: Share[]) => {
    setFailure(null);
    setShares(await api<Share[]>("/shares", { method: "PUT", body: next }));
  };

  const add = async (event: FormEvent) => {
    event.preventDefault();
    try {
      await save([...(shares ?? []), { name: name.trim(), path: path.trim() }]);
      setName("");
      setPath("");
    } catch (error) {
      report(error);
    }
  };

  return (
    <main className="screen">
      <SetupTabs current="shares" />
      <h1 className="screen-title">{s.title}</h1>
      <p className="muted">{s.intro}</p>
      {!pcReady && <p className="empty">{t.pcOffFirst}</p>}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <ul className="rows">
        {shares?.map((share) => (
          <li className="row" key={share.name} data-testid="share-row">
            <strong>{share.name}</strong>
            <code className="row-command">{share.path}</code>
            <ConfirmAction
              label={t.engines.remove}
              title={fill(t.engines.removeTitle, { name: share.name })}
              body={s.removeBody}
              className="text-action"
              onConfirm={() => void save(shares.filter((item) => item.name !== share.name)).catch(report)}
            />
          </li>
        ))}
      </ul>
      {pcReady && (
        <form className="form" onSubmit={(event) => void add(event)}>
          <label>
            {s.name}
            <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label>
            {s.path}
            <input required spellCheck={false} autoCapitalize="off" value={path} onChange={(e) => setPath(e.target.value)} />
          </label>
          <button type="submit" className="button primary" disabled={!name.trim() || !path.trim()}>
            {s.add}
          </button>
        </form>
      )}
    </main>
  );
}
