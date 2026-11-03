import { useState, type ChangeEvent } from "react";
import { ConfirmDialog } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { CameraInput } from "./Camera";
import { DestinationPicker } from "./DestinationPicker";
import {
  canPickFolders,
  displayLocation,
  ensureFolder,
  fileQuery,
  foldersFor,
  joinPath,
  photoDay,
  photoName,
  sendFile,
  type FileLocation,
  type UploadSettings,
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
  shares: string[];
  browsing: FileLocation;
  settings: UploadSettings;
  onChanged: () => void;
}

export function UploadPanel({ shares, browsing, settings, onChanged }: Props) {
  const { t } = useI18n();
  const f = t.files;
  const [status, setStatus] = useState<Status>({ phase: "idle" });
  const [nextOnly, setNextOnly] = useState<FileLocation | null>(null);
  const [picking, setPicking] = useState(false);

  const usable = (location?: FileLocation) => (location && !location.invalid ? location : undefined);
  const fileBase = usable(settings.defaultLocation) ?? browsing;
  const photoBase = usable(settings.cameraLocation) ?? fileBase;
  const fileTo = nextOnly ?? fileBase;
  const photoTo = nextOnly ?? photoBase;
  const sending = status.phase === "sending";

  const finish = (message: string) => {
    setStatus({ phase: "done", message });
    onChanged();
  };
  const uploaded = (name: string, to: FileLocation) => fill(f.uploadedTo, { name, to: displayLocation(to) });
  const failed = (name: string, retry?: () => void) => setStatus({ phase: "failed", message: fill(f.failed, { name }), retry });

  const putFile = async (file: File, to: FileLocation, overwrite: boolean) => {
    setStatus({ phase: "sending", name: file.name, percent: 0 });
    const extra: Record<string, string> = overwrite ? { overwrite: "true", confirmed: "true" } : {};
    const { status: code } = await sendFile(contentUrl(to, file.name, extra), file, OCTET_STREAM, (percent) =>
      setStatus({ phase: "sending", name: file.name, percent }),
    );
    if (code === 409) return setStatus({ phase: "replace", file, to });
    if (!succeeded(code)) return failed(file.name, () => void putFile(file, to, false));
    finish(uploaded(file.name, to));
  };

  const extract = async (file: File, to: FileLocation, overwrite: boolean) => {
    setStatus({ phase: "sending", name: file.name, percent: 0 });
    const extra: Record<string, string> = overwrite ? { overwrite: "true", confirmed: "true" } : {};
    const url = `/api/v1/files/archive?${fileQuery(to.share, to.folder, extra)}`;
    const { status: code, body } = await sendFile(url, file, "application/zip", (percent) =>
      setStatus({ phase: "sending", name: file.name, percent }),
    );
    if (code === 409) return setStatus({ phase: "zip-conflict", file, to, conflicts: conflictsIn(body) });
    if (!succeeded(code)) return failed(file.name, () => void extract(file, to, false));
    finish(fill(f.extracted, { name: file.name, to: displayLocation(to) }));
  };

  const onFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setNextOnly(null);
    if (file.name.toLowerCase().endsWith(".zip")) setStatus({ phase: "zip", file, to: fileTo });
    else void putFile(file, fileTo, false);
  };

  const sendPhoto = async (file: File) => {
    const dated = !nextOnly && settings.cameraDatedSubfolder;
    const to = dated ? { ...photoTo, folder: joinPath(photoTo.folder, photoDay(file)) } : photoTo;
    setNextOnly(null);
    setStatus({ phase: "sending", name: photoName(file), percent: 0 });
    const retry = () => void sendPhoto(file);
    try {
      if (dated) await ensureFolder(to.share, to.folder);
    } catch {
      return failed(photoName(file), retry);
    }
    // Never replaces a photo: a name already taken gets the next number.
    for (let attempt = 1; attempt <= MAX_NAME_ATTEMPTS; attempt++) {
      const name = photoName(file, attempt);
      const { status: code } = await sendFile(contentUrl(to, name), file, OCTET_STREAM, (percent) =>
        setStatus({ phase: "sending", name, percent }),
      );
      if (code === 409) continue;
      if (!succeeded(code)) return failed(name, retry);
      return finish(uploaded(name, to));
    }
    failed(photoName(file), retry);
  };

  const sendFolder = async (files: File[], to: FileLocation) => {
    const relative = files.map((file) => file.webkitRelativePath || file.name);
    setStatus({ phase: "sending", name: relative[0], percent: 0 });
    for (const folder of foldersFor(relative)) {
      await ensureFolder(to.share, joinPath(to.folder, folder)).catch(() => undefined);
    }
    const skipped: string[] = [];
    for (const [index, file] of files.entries()) {
      const name = relative[index];
      const { status: code } = await sendFile(contentUrl(to, name), file, OCTET_STREAM, (percent) =>
        setStatus({ phase: "sending", name, percent }),
      );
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
    setNextOnly(null);
    void sendFolder(files, fileTo);
  };

  const dismiss = () => setStatus({ phase: "idle" });
  return (
    <section className="upload-panel">
      <div className="destination">
        <p data-testid="file-destination">{fill(f.goesTo, { to: displayLocation(fileTo) })}</p>
        <button type="button" className="text-action" onClick={() => setPicking(true)}>
          {f.changeNext}
        </button>
      </div>
      <label className={sending ? "button primary upload is-disabled" : "button primary upload"}>
        {f.upload}
        <input type="file" className="sr-only" disabled={sending} onChange={onFile} />
      </label>
      <CameraInput className="button upload" disabled={sending} onPhoto={(file) => void sendPhoto(file)} />
      <p className="muted file-meta" data-testid="photo-destination">
        {fill(f.photosGoTo, { to: displayLocation(photoTo) })}
      </p>
      {canPickFolders() ? (
        <label className={sending ? "button upload is-disabled" : "button upload"}>
          {f.uploadFolder}
          <input type="file" className="sr-only" disabled={sending} multiple {...{ webkitdirectory: "" }} onChange={onFolder} />
        </label>
      ) : (
        <p className="muted file-meta" data-testid="folder-fallback">
          {f.folderFallback}
        </p>
      )}

      {status.phase === "sending" && (
        <p className="muted" role="status">
          {fill(f.uploading, { name: status.name, percent: String(status.percent) })}
        </p>
      )}
      {status.phase === "done" && (
        <p className="success" role="status" data-testid="upload-status">
          {status.message}
        </p>
      )}
      {status.phase === "failed" && (
        <div role="alert" className="alert alert-action">
          <span>{status.message}</span>
          {status.retry && (
            <button type="button" className="text-action" onClick={status.retry}>
              {f.retry}
            </button>
          )}
        </div>
      )}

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
          <button type="button" className="text-action" onClick={() => void putFile(status.file, status.to, false)}>
            {f.keepZip}
          </button>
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
          <pre className="command">{status.conflicts.join("\n")}</pre>
        </ConfirmDialog>
      )}
      {picking && (
        <DestinationPicker
          title={f.changeNext}
          shares={shares}
          initial={fileTo}
          onCancel={() => setPicking(false)}
          onPick={(location) => {
            setNextOnly(location);
            setPicking(false);
          }}
        />
      )}
    </section>
  );
}
