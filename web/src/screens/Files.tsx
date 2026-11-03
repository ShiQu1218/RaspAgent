import { useCallback, useEffect, useRef, useState, type ChangeEvent } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction, ConfirmDialog } from "../app/ConfirmAction";
import { usePcReady } from "../app/LiveStatus";
import { fill, useI18n } from "../i18n";

type Entry = components["schemas"]["FileEntry"];
type Share = components["schemas"]["Share"];

type Upload =
  | { phase: "sending"; file: File; percent: number }
  | { phase: "conflict"; file: File }
  | { phase: "failed"; file: File }
  | { phase: "done"; file: File };

function size(bytes: number) {
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(1)} GB`;
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.ceil(bytes / 1024)} KB`;
}

const join = (folder: string, name: string) => (folder ? `${folder}/${name}` : name);
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "short", hourCycle: "h23" });

/** XMLHttpRequest because fetch still cannot report upload progress. */
function sendFile(url: string, file: File, onProgress: (percent: number) => void): Promise<number> {
  return new Promise((resolve) => {
    const request = new XMLHttpRequest();
    request.open("PUT", url);
    request.setRequestHeader("Content-Type", "application/octet-stream");
    request.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(Math.round((event.loaded / event.total) * 100));
    };
    request.onload = () => resolve(request.status);
    request.onerror = () => resolve(0);
    request.onabort = () => resolve(0);
    request.send(file);
  });
}

export function Files() {
  const { t } = useI18n();
  const f = t.files;
  const pcReady = usePcReady();
  const [shares, setShares] = useState<Share[] | null>(null);
  const [share, setShare] = useState("");
  const [folder, setFolder] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [failure, setFailure] = useState<string | null>(null);
  const [upload, setUpload] = useState<Upload | null>(null);
  const picker = useRef<HTMLInputElement>(null);

  const current = share || shares?.[0]?.name || "";

  useEffect(() => {
    if (!pcReady) return;
    api<Share[]>("/shares").then(setShares, () => setFailure(t.error.unreachable));
  }, [pcReady, t]);

  const load = useCallback(async () => {
    if (!current) return;
    const query = new URLSearchParams({ share: current, ...(folder ? { path: folder } : {}) });
    try {
      setEntries(await api<Entry[]>(`/files?${query}`));
      setFailure(null);
    } catch (error) {
      setEntries([]);
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  }, [current, folder, t]);

  useEffect(() => {
    if (pcReady) void load();
  }, [load, pcReady]);

  if (!pcReady) {
    return (
      <main className="screen">
        <h1 className="screen-title">{f.title}</h1>
        <p className="empty">{t.pcOffFirst}</p>
      </main>
    );
  }

  const contentUrl = (name: string, extra: Record<string, string> = {}) =>
    `/api/v1/files/content?${new URLSearchParams({ share: current, path: join(folder, name), ...extra })}`;

  const startUpload = async (file: File, overwrite: boolean) => {
    setUpload({ phase: "sending", file, percent: 0 });
    const extra: Record<string, string> = overwrite ? { overwrite: "true", confirmed: "true" } : {};
    const status = await sendFile(contentUrl(file.name, extra), file, (percent) =>
      setUpload({ phase: "sending", file, percent }),
    );
    if (status === 409) return setUpload({ phase: "conflict", file });
    if (status < 200 || status >= 300) return setUpload({ phase: "failed", file });
    setUpload({ phase: "done", file });
    void load();
  };

  const onPick = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    if (picker.current) picker.current.value = "";
    if (file) void startUpload(file, false);
  };

  const remove = async (name: string) => {
    try {
      await api(contentUrl(name, { confirmed: "true" }).replace("/api/v1", ""), { method: "DELETE" });
      void load();
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  };

  if (shares?.length === 0) {
    return (
      <main className="screen">
        <h1 className="screen-title">{f.title}</h1>
        <p className="empty">{f.noShares}</p>
      </main>
    );
  }

  const sending = upload?.phase === "sending";
  return (
    <main className="screen">
      <div className="screen-head">
        <h1 className="screen-title">{f.title}</h1>
        {shares && shares.length > 1 && (
          <label>
            <span className="sr-only">{f.share}</span>
            <select
              value={current}
              onChange={(e) => {
                setShare(e.target.value);
                setFolder("");
              }}
            >
              {shares.map((candidate) => (
                <option key={candidate.name}>{candidate.name}</option>
              ))}
            </select>
          </label>
        )}
      </div>

      <label className={sending ? "button primary upload is-disabled" : "button primary upload"}>
        {f.upload}
        <input ref={picker} type="file" className="sr-only" disabled={sending} onChange={onPick} />
      </label>

      {upload?.phase === "sending" && (
        <p className="muted" role="status">
          {fill(f.uploading, { name: upload.file.name, percent: String(upload.percent) })}
        </p>
      )}
      {upload?.phase === "done" && (
        <p className="success" role="status" data-testid="upload-status">
          {fill(f.uploaded, { name: upload.file.name })}
        </p>
      )}
      {upload?.phase === "failed" && (
        <div role="alert" className="alert alert-action">
          <span>{fill(f.failed, { name: upload.file.name })}</span>
          <button type="button" className="text-action" onClick={() => void startUpload(upload.file, false)}>
            {f.retry}
          </button>
        </div>
      )}
      {upload?.phase === "conflict" && (
        <ConfirmDialog
          title={fill(f.replaceTitle, { name: upload.file.name })}
          confirmLabel={f.replace}
          danger
          onCancel={() => setUpload(null)}
          onConfirm={() => void startUpload(upload.file, true)}
        >
          <p>{f.replaceBody}</p>
        </ConfirmDialog>
      )}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}

      {folder && (
        <button
          type="button"
          className="text-action up-level"
          onClick={() => setFolder(folder.includes("/") ? folder.slice(0, folder.lastIndexOf("/")) : "")}
        >
          {f.up}
        </button>
      )}
      {entries.length === 0 && !failure && <p className="empty">{f.empty}</p>}
      <ul className="rows">
        {entries.map((entry) => (
          <li key={entry.name} className="row file" data-testid="file-row">
            {entry.isDir ? (
              <button type="button" className="file-name" onClick={() => setFolder(join(folder, entry.name))}>
                {entry.name}/
              </button>
            ) : (
              <a className="file-name" href={contentUrl(entry.name)} download={entry.name}>
                {entry.name}
              </a>
            )}
            <p className="muted file-meta">
              {!entry.isDir && <span>{size(entry.sizeBytes)} · </span>}
              {dateFormat.format(new Date(entry.modifiedAt))}
            </p>
            {!entry.isDir && (
              <ConfirmAction
                label={f.remove}
                title={fill(f.removeTitle, { name: entry.name })}
                body={f.removeBody}
                className="text-action"
                onConfirm={() => void remove(entry.name)}
              />
            )}
          </li>
        ))}
      </ul>
    </main>
  );
}
