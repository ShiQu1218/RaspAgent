import { useEffect, useRef, useState, type ReactNode, type ChangeEvent } from "react";
import { Sheet } from "../../ui/Sheet";
import { Button, ListGroup, ListRow } from "../../ui/primitives";
import { Icon } from "../../ui/Icon";
import { TransferTray } from "./TransferTray";
import { fill, useI18n } from "../../i18n";
import { CameraInput } from "./Camera";
import { Clipboard } from "./Clipboard";

import {
  canPickFolders,
  displayLocation,
  ensureFolder,
  fileQuery,
  foldersFor,
  joinPath,
  photoName,
  sendFile,
  type FileLocation,
} from "./transfer";

const MAX_NAME_ATTEMPTS = 99;
const OCTET_STREAM = "application/octet-stream";

type Status =
  | { phase: "idle" }
  | { phase: "sending"; name: string; percent: number }
  | { phase: "done"; message: string }
  | { phase: "failed"; message: string; retry?: () => void }
  | { phase: "replace"; file: File; to: FileLocation }
  | { phase: "zip"; file: File; to: FileLocation }
  | { phase: "zip-conflict"; file: File; to: FileLocation; conflicts: string[] };

const contentUrl = (to: FileLocation, name: string, extra: Record<string, string> = {}) =>
  `/api/v1/files/content?${fileQuery(to.share, joinPath(to.folder, name), extra)}`;

const succeeded = (status: number) => status >= 200 && status < 300;

function conflictsIn(body: string): string[] {
  try {
    const conflicts = (JSON.parse(body) as { error?: { conflicts?: unknown } }).error?.conflicts;
    return Array.isArray(conflicts) ? conflicts.map(String) : [];
  } catch {
    return [];
  }
}

interface Props {
  browsing: FileLocation;
  onChanged: () => void;
  open: boolean;
  onClose: () => void;
  uploadsDisabled: boolean;
  focusTarget: HTMLElement | null;
}

export function UploadSheet({ browsing, onChanged, open, onClose, uploadsDisabled, focusTarget }: Props) {
  const { t } = useI18n();
  const f = t.files;
  const [clipboard, setClipboard] = useState(false);
  const [status, setStatus] = useState<Status>({ phase: "idle" });
  const controller = useRef<AbortController | null>(null);
  const queue = useRef<File[]>([]);
  const destination = useRef<FileLocation>(browsing);
  useEffect(() => () => controller.current?.abort(), []);
  const fileTo = browsing;
  useEffect(() => {
    if (!open) return;
    return () => focusTarget?.focus();
  }, [open, focusTarget]);
  useEffect(() => {
    if (!["replace", "zip", "zip-conflict"].includes(status.phase)) return;
    return () => focusTarget?.focus();
  }, [status.phase, focusTarget]);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);

  const send = async (url: string, file: File, contentType: string, onProgress: (percent: number) => void) => {
    controller.current = new AbortController();
    const signal = controller.current.signal;
    const result = await sendFile(url, file, contentType, onProgress, signal);
    return signal.aborted ? { status: -1, body: "" } : result;
  };
  const cancel = () => { queue.current = []; controller.current?.abort(); setStatus({ phase: "idle" }); };
  const finish = (message: string) => {
    setStatus({ phase: "done", message });
    onChanged();
    const next = queue.current.shift();
    if (next) selectFile(next, destination.current);
  };
  const uploaded = (name: string, to: FileLocation) => fill(f.uploadedTo, { name, to: displayLocation(to) });
  const failed = (name: string, retry?: () => void) => setStatus({ phase: "failed", message: fill(f.failed, { name }), retry });

  const putFile = async (file: File, to: FileLocation, overwrite: boolean) => {
    setStatus({ phase: "sending", name: file.name, percent: 0 });
    const extra: Record<string, string> = overwrite ? { overwrite: "true", confirmed: "true" } : {};
    const { status: code } = await send(contentUrl(to, file.name, extra), file, OCTET_STREAM, (percent) =>
      setStatus({ phase: "sending", name: file.name, percent }),
    );
    if (code === -1) return;
    if (code === 409) return setStatus({ phase: "replace", file, to });
    if (!succeeded(code)) return failed(file.name, () => void putFile(file, to, false));
    finish(uploaded(file.name, to));
  };

  const extract = async (file: File, to: FileLocation, overwrite: boolean) => {
    setStatus({ phase: "sending", name: file.name, percent: 0 });
    const extra: Record<string, string> = overwrite ? { overwrite: "true", confirmed: "true" } : {};
    const url = `/api/v1/files/archive?${fileQuery(to.share, to.folder, extra)}`;
    const { status: code, body } = await send(url, file, "application/zip", (percent) =>
      setStatus({ phase: "sending", name: file.name, percent }),
    );
    if (code === -1) return;
    if (code === 409) return setStatus({ phase: "zip-conflict", file, to, conflicts: conflictsIn(body) });
    if (!succeeded(code)) return failed(file.name, () => void extract(file, to, false));
    finish(fill(f.extracted, { name: file.name, to: displayLocation(to) }));
  };

  const selectFile = (file: File, to: FileLocation) => {
    if (file.name.toLowerCase().endsWith(".zip")) setStatus({ phase: "zip", file, to });
    else void putFile(file, to, false);
  };
  const onFile = (event: ChangeEvent<HTMLInputElement>) => {
    const files = [...(event.target.files ?? [])];
    event.target.value = "";
    const file = files.shift();
    if (!file) return;
    onClose();
    destination.current = fileTo;
    queue.current = files;
    selectFile(file, fileTo);
  };

  const sendPhoto = async (file: File, to: FileLocation = fileTo) => {
    onClose();
    queue.current = [];
    const retry = () => void sendPhoto(file, to);
    for (let attempt = 1; attempt <= MAX_NAME_ATTEMPTS; attempt++) {
      const name = photoName(file, attempt);
      setStatus({ phase: "sending", name, percent: 0 });
      const { status: code } = await send(contentUrl(to, name), file, OCTET_STREAM, (percent) => setStatus({ phase: "sending", name, percent }));
      if (code === -1) return;
      if (code === 409) continue;
      if (!succeeded(code)) return failed(name, retry);
      return finish(uploaded(name, to));
    }
    failed(photoName(file), retry);
  };

  const sendFolder = async (files: File[], to: FileLocation) => {
    queue.current = [];
    const foldersController = new AbortController();
    controller.current = foldersController;
    const relative = files.map((file) => file.webkitRelativePath || file.name);
    setStatus({ phase: "sending", name: relative[0], percent: 0 });
    for (const folder of foldersFor(relative)) {
      try { await ensureFolder(to.share, joinPath(to.folder, folder)); }
      catch { if (!foldersController.signal.aborted) failed(folder); return; }
      if (foldersController.signal.aborted) return;
    }
    const skipped: string[] = [];
    for (const [index, file] of files.entries()) {
      const name = relative[index];
      const { status: code } = await send(contentUrl(to, name), file, OCTET_STREAM, (percent) =>
        setStatus({ phase: "sending", name, percent }),
      );
      if (code === -1) return;
      if (!succeeded(code)) skipped.push(name);
    }
    onChanged();
    const counts = { done: String(files.length - skipped.length), total: String(files.length) };
    if (skipped.length === 0) setStatus({ phase: "done", message: fill(f.folderDone, { ...counts, to: displayLocation(to) }) });
    else setStatus({ phase: "failed", message: `${fill(f.folderPartial, counts)} ${skipped.join(", ")}` });
  };

  const onFolder = (event: ChangeEvent<HTMLInputElement>) => {
    const files = [...(event.target.files ?? [])];
    event.target.value = "";
    if (files.length === 0) return;
    onClose();
    void sendFolder(files, fileTo);
  };

  const uploadDisabled = uploadsDisabled || status.phase === "sending";
  const dismiss = () => { queue.current = []; setStatus({ phase: "idle" }); };
  return (
    <>
      {open && <Sheet title={f.add} onClose={onClose}>
        <p className="meta mono" data-testid="file-destination">{fill(f.goesTo, { to: displayLocation(fileTo) })}</p>
        <Button block disabled={uploadDisabled} onClick={() => fileInput.current?.click()}><Icon name="upload" />{f.upload}</Button>
        <input ref={fileInput} aria-label={f.upload} type="file" disabled={uploadDisabled} hidden multiple onChange={onFile} />
        <CameraInput disabled={uploadDisabled} className="btn btn-block" onPhoto={(file) => void sendPhoto(file)} />
        {canPickFolders() ? <><Button block disabled={uploadDisabled} onClick={() => folderInput.current?.click()}><Icon name="folder" />{f.uploadFolder}</Button><input ref={folderInput} aria-label={f.uploadFolder} type="file" disabled={uploadDisabled} hidden multiple {...{ webkitdirectory: "" }} onChange={onFolder} /></> : <p className="meta" data-testid="folder-fallback">{f.folderFallback}</p>}
        <ListGroup><ListRow label={f.sendClipboard} leading={<Icon name="clipboard" />} onClick={() => { onClose(); setClipboard(true); }} /></ListGroup>
        <Button block onClick={onClose}>{t.action.cancel}</Button>
      </Sheet>}
      {clipboard && <Sheet title={f.clipboard} onClose={() => setClipboard(false)}><Clipboard onBack={() => setClipboard(false)} /></Sheet>}
      <TransferTray status={status} onCancel={cancel} />
      {status.phase === "replace" && (
        <ConfirmDialog
          title={fill(f.replaceTitle, { name: status.file.name })}
          confirmLabel={f.replace}
          danger
          onCancel={dismiss}
          onConfirm={() => void putFile(status.file, status.to, true)}
        >
          <p>{f.replaceBody}</p>
        </ConfirmDialog>
      )}
      {status.phase === "zip" && (
        <ConfirmDialog
          title={status.file.name}
          confirmLabel={f.extract}
          onCancel={dismiss}
          onConfirm={() => void extract(status.file, status.to, false)}
        >
          <p>{fill(f.extractBody, { to: displayLocation(status.to) })}</p>
          <Button variant="ghost" onClick={() => void putFile(status.file, status.to, false)}>
            {f.keepZip}
          </Button>
        </ConfirmDialog>
      )}
      {status.phase === "zip-conflict" && (
        <ConfirmDialog
          title={f.extractConflictTitle}
          confirmLabel={f.replaceThem}
          danger
          onCancel={dismiss}
          onConfirm={() => void extract(status.file, status.to, true)}
        >
          <p>{f.replaceBody}</p>
          <pre className="mono">{status.conflicts.join("\n")}</pre>
        </ConfirmDialog>
      )}
    </>
  );
}

function ConfirmDialog({ title, children, confirmLabel, danger, onConfirm, onCancel }: { title: string; children: ReactNode; confirmLabel: string; danger?: boolean; onConfirm: () => void; onCancel: () => void }) {
  const { t } = useI18n();
  return <Sheet title={title} onClose={onCancel}>{children}<div className="sheet-actions"><Button autoFocus onClick={onCancel}>{t.action.cancel}</Button><Button variant={danger ? "danger" : "primary"} onClick={onConfirm}>{confirmLabel}</Button></div></Sheet>;
}
