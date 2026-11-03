import { Button, ScreenHeader } from "../../ui/primitives";
import { useDrawerButton } from "../../app/Shell";
import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";

type Share = components["schemas"]["Share"];

export function Shares() {
  const menuButton = useDrawerButton();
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
    <>
      <ScreenHeader menuButton={menuButton} />
      <div className="page settings-page">
        <h1 className="headline">{s.title}</h1>
        <p className="meta">{s.intro}</p>
        <Button href="#/settings/folders/uploads">{t.files.locations}</Button>
        {!pcReady && <p className="meta">{t.pcOffFirst}</p>}
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        <ul className="list-group">
          {shares?.map((share) => (
            <li className="list-row settings-stack" key={share.name} data-testid="share-row">
              <strong>{share.name}</strong>
              <code className="mono meta">{share.path}</code>
              <ConfirmAction
                label={t.engines.remove}
                title={fill(t.engines.removeTitle, { name: share.name })}
                body={s.removeBody}
                onConfirm={() => void save(shares.filter((item) => item.name !== share.name)).catch(report)}
              />
            </li>
          ))}
        </ul>
        {pcReady && (
          <form className="settings-stack" onSubmit={(event) => void add(event)}>
            <label className="field">
              {s.name}
              <input className="input" required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
            </label>
            <label className="field">
              {s.path}
              <input className="input mono" placeholder="D:\Shared" required spellCheck={false} autoCapitalize="off" value={path} onChange={(e) => setPath(e.target.value)} />
            </label>
            <Button type="submit" variant="primary" disabled={!name.trim() || !path.trim()}>
              {s.add}
            </Button>
          </form>
        )}
      </div></>
  );
}
