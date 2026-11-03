import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useLiveStatus } from "../../app/LiveStatus";
import { safeDecode } from "../../app/routes";
import { useDrawerButton } from "../../app/Shell";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, IconButton, ListGroup, ListRow, Menu, ScreenHeader } from "../../ui/primitives";
import { Icon } from "../../ui/Icon";
import { Sheet } from "../../ui/Sheet";
import { fileQuery, joinPath, type UploadSettings } from "./transfer";
import { UploadSheet } from "./UploadSheet";
import "./files.css";

type Entry = components["schemas"]["FileEntry"];
type Folder = components["schemas"]["Share"];
const size = (bytes: number) => bytes >= 1024 ** 2 ? `${(bytes / 1024 ** 2).toFixed(1)} MB` : `${Math.ceil(bytes / 1024)} KB`;

export function FilesScreen() {
  const { t } = useI18n();
  const f = t.files;
  const { status, unreachable } = useLiveStatus();
  const online = !unreachable && ["online-ready", "online-no-session"].includes(status?.pc.state ?? "");
  const [folders, setFolders] = useState<Folder[]>([]);
  const requestId = useRef(0);
  const [entries, setEntries] = useState<Entry[]>([]);
  const [settings, setSettings] = useState<UploadSettings | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const deleteTrigger = useRef<HTMLElement | null>(null);
  const [removing, setRemoving] = useState<(Entry & { share: string; path: string }) | null>(null);
  const uploadTrigger = useRef<HTMLElement | null>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!removing) return;
    return () => deleteTrigger.current?.focus();
  }, [removing]);
  const [revision, refresh] = useState(0);
  // Keep folder navigation in the hash so browser Back restores the viewed folder.
  const parts = location.hash.split("/").slice(2).map(safeDecode);
  const share = parts[0] ?? "";
  const path = parts.slice(1).join("/");
  const browse = (name = "", folder = "") => { requestId.current++; setEntries([]); location.hash = "#/files" + [name, ...folder.split("/")].filter(Boolean).map((part) => `/${encodeURIComponent(part)}`).join(""); };
  useEffect(() => {
    const changed = () => refresh((n) => n + 1);
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  }, []);
  useEffect(() => {
    if (!online) return;
    api<Folder[]>("/shares").then(setFolders, () => setFailure(t.error.unreachable));
    api<UploadSettings>("/settings/uploads").then(setSettings, () => setFailure(t.error.unreachable));
  }, [online, t]);
  const load = useCallback(async () => {
    const id = ++requestId.current;
    setEntries([]);
    if (!share) return;
    try {
      const result = await api<Entry[]>(`/files?${fileQuery(share, path)}`);
      if (id !== requestId.current) return;
      setEntries(result); setFailure(null);
    }
    catch (error) { if (id === requestId.current) setFailure(error instanceof ApiError ? error.message : t.error.unreachable); }
  }, [share, path, t]);
  useEffect(() => {
    if (online) void load();
    return () => { requestId.current++; };
  }, [online, load, revision]);
  const content = (entry: Entry) => `/api/v1/files/${entry.isDir ? "archive" : "content"}?${fileQuery(share, joinPath(path, entry.name))}`;
  const remove = async () => {
    if (!removing || busy) return;
    setBusy(true);
    try { await api(`/files/content?${fileQuery(removing.share, joinPath(removing.path, removing.name), { confirmed: "true" })}`, { method: "DELETE" }); setRemoving(null); await load(); }
    catch (error) { setFailure(error instanceof ApiError ? error.message : t.error.unreachable); setRemoving(null); }
    finally { setBusy(false); }
  };
  const invalidDefault = settings?.defaultLocation && (settings?.defaultLocation.invalid || !folders.some((folder) => folder.name === settings?.defaultLocation?.share));
  const defaultLocation = settings?.defaultLocation && !settings?.defaultLocation.invalid && folders.some((folder) => folder.name === settings?.defaultLocation?.share) ? settings?.defaultLocation : { share: folders[0]?.name ?? "", folder: "" };
  return <>
    <ScreenHeader menuButton={useDrawerButton()} title={f.title} />
    <div className="page files-page">
      {!online ? <p className="meta">{t.pcOffFirst}</p> : <>
        <div className="files-toolbar">
          <nav aria-label={f.breadcrumb} className="files-breadcrumb">
            <Button variant="ghost" onClick={() => browse()}>{f.title}</Button>
            {parts.map((part, index) => <Button key={index} variant="ghost" onClick={() => browse(parts[0], parts.slice(1, index + 1).join("/"))}>{part}</Button>)}
          </nav>
          <IconButton icon="plus" label={f.add} disabled={!folders.length || uploading || (!share && (!settings || !!invalidDefault))} onClick={() => { uploadTrigger.current = document.activeElement as HTMLElement; setUploadOpen(true); }} />
          {share && <Menu label={f.folderActions} items={[{ label: f.downloadFolder, href: `/api/v1/files/archive?${fileQuery(share, path)}` }]} />}
        </div>
        {!share && invalidDefault && <Alert tone="warn">{fill(f.shareRemoved, { share: settings!.defaultLocation!.share })}</Alert>}
        {failure && <Alert tone="danger">{failure}</Alert>}
        {!share ? folders.length ? <ListGroup>{folders.map((folder) => <ListRow key={folder.name} label={folder.name} leading={<Icon name="folder" />} onClick={() => browse(folder.name)} />)}</ListGroup> : <p className="meta">{f.noShares}</p> : <>
          {entries.length === 0 && !failure && <p className="meta">{f.empty}</p>}
          <ListGroup>
            {entries.map((entry) => (
              <ListRow
                key={entry.name}
                testId="file-row"
                leading={<Icon name={entry.isDir ? "folder" : "file"} />}
                label={entry.isDir ? (
                  <Button variant="ghost" onClick={() => browse(share, joinPath(path, entry.name))}>{entry.name}</Button>
                ) : (
                  <Button href={content(entry)} variant="ghost">{entry.name}</Button>
                )}
                detail={<span className="meta mono">{!entry.isDir && `${size(entry.sizeBytes)} · `}{new Date(entry.modifiedAt).toLocaleString()}</span>}
                trailing={
                  <Menu
                    label={fill(f.rowActions, { name: entry.name })}
                    items={[
                      { label: entry.isDir ? f.downloadFolder : f.download, href: content(entry) },
                      ...(!entry.isDir ? [{
                        label: f.remove,
                        danger: true,
                        onSelect: () => {
                          // The menu item disappears before the sheet opens.
                          deleteTrigger.current = document.activeElement?.closest(".menu")?.querySelector("button") ?? null;
                          setRemoving({ ...entry, share, path });
                        },
                      }] : []),
                    ]}
                  />
                }
              />
            ))}
          </ListGroup>
        </>}
        <UploadSheet focusTarget={uploadTrigger.current} open={uploadOpen} onClose={() => setUploadOpen(false)} browsing={share ? { share, folder: path } : defaultLocation} onActive={setUploading} onChanged={() => refresh((n) => n + 1)} />
      </>}
    </div>
    {removing && <Sheet title={fill(f.removeTitle, { name: removing.name })} onClose={() => { if (!busy) setRemoving(null); }}><p>{f.removeBody}</p><div className="sheet-actions"><Button autoFocus disabled={busy} onClick={() => setRemoving(null)}>{t.action.cancel}</Button><Button variant="danger" disabled={busy} onClick={() => void remove()}>{f.remove}</Button></div></Sheet>}
  </>;
}
