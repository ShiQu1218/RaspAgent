import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { Button, IconButton, ListGroup, ListRow, Tile, TransferBar } from "../../ui/primitives";
import { Icon } from "../../ui/Icon";
import { FolderBrowser } from "../settings/FolderBrowser";
import { canPickFolders, locationForPath, shareForPath, type UploadSettings } from "./transfer";
import { useTransfers, type TransferItem } from "./TransferContext";
import { TextSheet } from "./TextSheet";

type Folder = components["schemas"]["Share"];
const fileSize = (bytes: number) => bytes >= 1024 ** 2 ? `${(bytes / 1024 ** 2).toFixed(1)} MB` : `${Math.ceil(bytes / 1024)} KB`;
export function SendPanel({ online }: { online: boolean }) {
  const { t } = useI18n();
  const f = t.files;
  const transfers = useTransfers();
  const { items, running } = transfers;
  const [settings, setSettings] = useState<UploadSettings | null>(null);
  const [folders, setFolders] = useState<Folder[]>([]);
  const [failure, setFailure] = useState<string | null>(null);
  const [picking, setPicking] = useState(false);
  const [text, setText] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const photoInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!online) return;
    let current = true;
    Promise.all([api<UploadSettings>("/settings/uploads"), api<Folder[]>("/shares")]).then(([next, shares]) => { if (current) { setSettings(next); setFolders(shares); } }, () => { if (current) setFailure(t.error.unreachable); });
    return () => { current = false; };
  }, [online, t]);
  const destination = settings?.defaultLocation;
  const root = folders.find((folder) => folder.name === destination?.share);
  const realPath = root && destination && !destination.invalid ? (destination.folder ? root.path.replace(/[\\/]+$/, "") + "\\" + destination.folder.replace(/\//g, "\\") : root.path) : "";
  const pick = async (path: string) => {
    try {
      // Read the latest settings so changing a destination preserves other preferences.
      const [current, shares] = await Promise.all([api<UploadSettings>("/settings/uploads"), api<Folder[]>("/shares")]);
      let nextFolders = shares;
      let location = locationForPath(path, shares);
      if (!location) {
        const added = shareForPath(path, shares);
        nextFolders = await api<Folder[]>("/shares", { method: "PUT", body: [...shares, added] });
        location = { share: added.name, folder: "" };
      }
      setFolders(nextFolders);
      setSettings(await api<UploadSettings>("/settings/uploads", { method: "PUT", body: { ...current, defaultLocation: location } }));
      setPicking(false); setFailure(null);
    } catch (error) { setFailure(error instanceof ApiError ? error.message : t.error.unreachable); }
  };
  const select = (kind: TransferItem["kind"], input: HTMLInputElement) => { transfers.add(kind, [...(input.files ?? [])]); input.value = ""; };
  const ready = online && !!realPath && !!settings;
  const queued = items.filter((item) => item.phase === "queued");
  const failed = items.filter((item) => item.phase === "failed");
  const completed = items.length > 0 && !running && !queued.length;
  return <>
    <div className="send-tiles"><Tile icon="file" label={f.file} onClick={() => fileInput.current?.click()} /><Tile icon="image" label={f.photo} onClick={() => photoInput.current?.click()} />{canPickFolders() && <Tile icon="folder" label={f.folder} onClick={() => folderInput.current?.click()} />}<Tile icon="text" label={f.text} onClick={() => setText(true)} /></div>
    <input hidden ref={fileInput} type="file" aria-label={f.file} multiple onChange={(event) => select("file", event.target)} />
    <input hidden ref={photoInput} type="file" aria-label={f.photo} accept="image/*,video/*" multiple onChange={(event) => select("photo", event.target)} />
    {canPickFolders() ? <input hidden ref={folderInput} type="file" aria-label={f.folder} multiple {...{ webkitdirectory: "" }} onChange={(event) => select("folder", event.target)} /> : <p className="meta" data-testid="folder-fallback">{f.folderFallback}</p>}
    <div data-testid="send-queue">{items.length ? <ListGroup title={fill(f.toSend, { count: String(items.length) })}>{items.map((item) => <ListRow key={item.id} testId="send-item" leading={<Icon name={item.kind === "photo" ? "image" : item.kind === "folder" ? "folder" : "file"} />} label={item.name} detail={<>{item.message || (item.kind === "folder" ? fill(f.folderSize, { count: String(item.files.length), size: fileSize(item.files.reduce((sum, file) => sum + file.size, 0)) }) : fileSize(item.files[0].size))}{["sending", "done", "failed"].includes(item.phase) && <TransferBar percent={item.percent} state={item.phase as "sending" | "done" | "failed"} />}</>} trailing={item.phase === "queued" ? <IconButton icon="close" label={fill(f.removeQueued, { name: item.name })} onClick={() => transfers.remove(item.id)} /> : item.phase === "failed" ? <Button disabled={running || !ready} onClick={() => transfers.start(settings!, [item.id])}>{f.retry}</Button> : undefined} />)}</ListGroup> : <p className="meta">{f.chooseItems}</p>}</div>
    <ListGroup><ListRow testId="file-destination" label={t.shell.computer} leading={<Icon name="computer" />} detail={<span className="mono">{realPath ? fill(f.savesTo, { path: realPath }) : f.chooseDestination}</span>} trailing={f.change} onClick={() => setPicking(true)} /></ListGroup>
    {failure && <p className="alert" role="alert">{failure}</p>}
    <div className="send-actions">{running ? <Button block data-testid="send-button" onClick={transfers.cancel}>{t.action.cancel}</Button> : completed ? <><Button block data-testid="send-button" onClick={transfers.clear}>{f.clear}</Button>{failed.length > 0 && <Button disabled={!ready} onClick={() => transfers.start(settings!, failed.map((item) => item.id))}>{f.retryFailed}</Button>}<p className="meta" role="status" data-testid="upload-status">{fill(f.result, { done: String(items.filter((item) => item.phase === "done").length), failed: String(failed.length), skipped: String(items.filter((item) => item.phase === "skipped").length) })}</p></> : <Button block variant="primary" data-testid="send-button" disabled={!ready || !queued.length} onClick={() => transfers.start(settings!)}>{queued.length ? fill(f.sendItems, { count: String(queued.length) }) : t.files.sendNone}</Button>}</div>
    {picking && <FolderBrowser title={f.chooseDestination} initialPath={realPath} note={t.shares.browserNote} onCancel={() => setPicking(false)} onPick={(path) => void pick(path)} />}
    {text && <TextSheet onClose={() => setText(false)} />}
  </>;
}
