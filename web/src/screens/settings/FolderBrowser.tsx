import { useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";
import { Alert, Button, Field, ListGroup, ListRow } from "../../ui/primitives";
import { Icon } from "../../ui/Icon";
import { Sheet } from "../../ui/Sheet";

interface Props {
  title: string;
  initialPath?: string;
  note?: string;
  onPick: (path: string) => void;
  onCancel: () => void;
}

export function FolderBrowser({ title, initialPath = "", note, onPick, onCancel }: Props) {
  const { t } = useI18n();
  const f = t.files;
  const [path, setPath] = useState(initialPath);
  const [result, setResult] = useState<components["schemas"]["BrowseResult"] | null>(null);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState("");
  const [failure, setFailure] = useState<string | null>(null);
  const [trigger] = useState(() => document.activeElement instanceof HTMLElement ? document.activeElement : null);
  useEffect(() => () => trigger?.focus(), [trigger]);

  const message = (error: unknown) => {
    if (!(error instanceof ApiError)) return t.error.unreachable;
    if (["http_404", "not_found"].includes(error.code)) return f.browseUpdate;
    if (error.code === "file_exists") return f.folderExists;
    if (error.code === "invalid_name") return f.invalidName;
    if (error.code === "access_denied") return f.accessDenied;
    if (error.code === "invalid_path") return f.invalidPath;
    return t.error.unreachable;
  };

  useEffect(() => {
    let current = true;
    setResult(null);
    setFailure(null);
    api<components["schemas"]["BrowseResult"]>(`/browse?${new URLSearchParams({ path })}`).then(
      (next) => { if (current) setResult(next); },
      (error: unknown) => { if (current) setFailure(message(error)); },
    );
    return () => { current = false; };
  }, [path, t]);

  const open = (next: string) => { setPath(next); setCreating(false); setName(""); };
  const create = async () => {
    if (busy) return;
    setBusy(true); setFailure(null);
    try {
      const folder = await api<components["schemas"]["BrowseFolder"]>(`/browse/folder?${new URLSearchParams({ path, name })}`, { method: "POST" });
      open(folder.path);
    } catch (error) { setFailure(message(error)); }
    finally { setBusy(false); }
  };

  return <Sheet title={title} onClose={onCancel}>
    <p className="meta mono" data-testid="picker-path">{path || f.thisComputer}</p>
    <ListGroup>
      {path && result && <ListRow label={f.up} leading={<Icon name="back" />} onClick={() => open(result.parent)} />}
      {result?.folders.map((folder) => <ListRow key={folder.path} label={folder.name} leading={<Icon name="folder" />} trailing={<Icon name="chevronRight" />} onClick={() => open(folder.path)} />)}
    </ListGroup>
    {result?.folders.length === 0 && <p className="meta">{f.noFolders}</p>}
    {path && result && (creating ? <div className="settings-stack">
      <Field label={f.newFolder}><input className="input" autoFocus autoCapitalize="off" value={name} onChange={(event) => setName(event.target.value)} /></Field>
      <Button disabled={!name.trim() || busy} onClick={() => void create()}>{f.create}</Button>
    </div> : <Button onClick={() => setCreating(true)}>{f.newFolder}</Button>)}
    {failure && <Alert tone="danger">{failure}</Alert>}
    {note && <p className="meta">{note}</p>}
    <div className="sheet-actions">
      <Button onClick={onCancel}>{t.action.cancel}</Button>
      <Button variant="primary" disabled={!path || !result || busy} onClick={() => onPick(result!.path)}>{f.useFolder}</Button>
    </div>
  </Sheet>;
}
