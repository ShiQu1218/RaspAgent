import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { ConfirmAction } from "../app/ConfirmAction";
import { useLiveStatus } from "../app/LiveStatus";
import { fill, useI18n } from "../i18n";
import { Clipboard } from "./files/Clipboard";
import { fileQuery, joinPath, parentPath, type UploadSettings } from "./files/transfer";
import { UploadPanel } from "./files/UploadPanel";
import { UploadLocations } from "./UploadSettings";

type Entry = components["schemas"]["FileEntry"];
type Share = components["schemas"]["Share"];

function size(bytes: number) {
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(1)} GB`;
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.ceil(bytes / 1024)} KB`;
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "short", hourCycle: "h23" });

export function Files() {
  const { t } = useI18n();
  const f = t.files;
  const { status, unreachable } = useLiveStatus();
  const pcState = status?.pc.state;
  // Files are served by the PC service, so they work before anyone signs in.
  const pcOnline = !unreachable && (pcState === "online-ready" || pcState === "online-no-session");
  const [shares, setShares] = useState<Share[] | null>(null);
  const [share, setShare] = useState("");
  const [folder, setFolder] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [failure, setFailure] = useState<string | null>(null);
  const [settings, setSettings] = useState<UploadSettings>({});
  const [view, setView] = useState<"files" | "locations" | "clipboard">("files");

  const current = share || shares?.[0]?.name || "";

  useEffect(() => {
    if (!pcOnline) return;
    api<Share[]>("/shares").then(setShares, () => setFailure(t.error.unreachable));
    // Without saved settings, uploads simply go to the open folder.
    api<UploadSettings>("/settings/uploads").then(setSettings, () => setSettings({}));
  }, [pcOnline, t]);

  const load = useCallback(async () => {
    if (!current) return;
    try {
      setEntries(await api<Entry[]>(`/files?${fileQuery(current, folder)}`));
      setFailure(null);
    } catch (error) {
      setEntries([]);
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  }, [current, folder, t]);

  useEffect(() => {
    if (pcOnline) void load();
  }, [load, pcOnline]);

  if (!pcOnline) {
    return (
      <main className="screen">
        <h1 className="screen-title">{f.title}</h1>
        <p className="empty">{t.pcOffFirst}</p>
      </main>
    );
  }

  const contentUrl = (name: string, extra: Record<string, string> = {}) =>
    `/api/v1/files/content?${fileQuery(current, joinPath(folder, name), extra)}`;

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

  const shareNames = shares?.map((candidate) => candidate.name) ?? [];
  if (view === "clipboard") return <Clipboard onBack={() => setView("files")} />;
  if (view === "locations") {
    return <UploadLocations settings={settings} shares={shareNames} onBack={() => setView("files")} onSaved={setSettings} />;
  }

  const removedShare = [settings.defaultLocation, settings.cameraLocation].find((location) => location?.invalid)?.share;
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

      <div className="toolbar">
        <button type="button" className="text-action" onClick={() => setView("locations")}>
          {f.locations}
        </button>
        <button type="button" className="text-action" onClick={() => setView("clipboard")}>
          {f.clipboard}
        </button>
      </div>
      {removedShare && (
        <p role="alert" className="alert">
          {fill(f.shareRemoved, { share: removedShare })}
        </p>
      )}
      {current && (
        <UploadPanel shares={shareNames} browsing={{ share: current, folder }} settings={settings} onChanged={() => void load()} />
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
          onClick={() => setFolder(parentPath(folder))}
        >
          {f.up}
        </button>
      )}
      {current && (
        <a className="text-action" href={`/api/v1/files/archive?${fileQuery(current, folder)}`} download>
          {f.downloadFolder}
        </a>
      )}
      {entries.length === 0 && !failure && <p className="empty">{f.empty}</p>}
      <ul className="rows">
        {entries.map((entry) => (
          <li key={entry.name} className="row file" data-testid="file-row">
            {entry.isDir ? (
              <button type="button" className="file-name" onClick={() => setFolder(joinPath(folder, entry.name))}>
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
