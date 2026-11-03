import { SettingsHeader } from "./SettingsHeader";
import { Button, Disclosure } from "../../ui/primitives";
import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction } from "../../app/ConfirmAction";
import { usePcReady } from "../../app/LiveStatus";
import { fill, useI18n } from "../../i18n";

import { FolderBrowser } from "./FolderBrowser";
import { shareForPath } from "../files/transfer";

type Share = components["schemas"]["Share"];

export function Shares() {
  const { t } = useI18n();
  const s = t.shares;
  const pcReady = usePcReady();
  const [shares, setShares] = useState<Share[] | null>(null);
  const [picking, setPicking] = useState<Share | "add" | null>(null);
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
      <SettingsHeader title={s.title} />
      <div className="page settings-page">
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
              <Button disabled={!pcReady} onClick={() => setPicking(share)}>{s.changeLocation}</Button>
              <ConfirmAction
                label={t.engines.remove}
                title={fill(t.engines.removeTitle, { name: share.name })}
                body={s.removeBody}
                onConfirm={() => void save(shares.filter((item) => item.name !== share.name)).catch(report)}
              />
            </li>
          ))}
        </ul>
        {pcReady && <>
          <Button variant="primary" disabled={shares === null} onClick={() => setPicking("add")}>{s.add}</Button>
          <Disclosure summary={s.manual}>
          <form className="settings-stack" onSubmit={(event) => void add(event)}>
            <label className="field">
              {s.name}
              <input className="input" required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
            </label>
            <label className="field">
              {s.path}
              <input className="input mono" placeholder="D:\Shared" required spellCheck={false} autoCapitalize="off" value={path} onChange={(e) => setPath(e.target.value)} />
            </label>
            <Button type="submit" variant="primary" disabled={shares === null || !name.trim() || !path.trim()}>
              {s.add}
            </Button>
          </form>
          </Disclosure>
        </>}
        {picking && <FolderBrowser title={picking === "add" ? s.add : s.changeLocation} initialPath={picking === "add" ? undefined : picking.path} note={s.browserNote} onCancel={() => setPicking(null)} onPick={(path) => {
          const next = picking === "add" ? [...(shares ?? []), shareForPath(path, shares ?? [])] : (shares ?? []).map((share) => share.name === picking.name ? { ...share, path } : share);
          void save(next).then(() => setPicking(null), report);
        }} />}
      </div></>
  );
}
