import { useEffect, useId, useRef, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { displayLocation, fileQuery, joinPath, parentPath, type FileLocation } from "./transfer";

type Entry = components["schemas"]["FileEntry"];

interface Props {
  title: string;
  shares: string[];
  initial: FileLocation;
  onPick: (location: FileLocation) => void;
  onCancel: () => void;
}

export function DestinationPicker({ title, shares, initial, onPick, onCancel }: Props) {
  const { t } = useI18n();
  const f = t.files;
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const startsInShare = shares.includes(initial.share);
  const [share, setShare] = useState(startsInShare ? initial.share : (shares[0] ?? ""));
  const [folder, setFolder] = useState(startsInShare ? initial.folder : "");
  const [folders, setFolders] = useState<string[]>([]);
  const [name, setName] = useState("");
  const [failure, setFailure] = useState<string | null>(null);

  useEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal();
  }, []);

  const message = (error: unknown) => {
    if (error instanceof ApiError && error.code === "invalid_name") return f.invalidName;
    if (error instanceof ApiError && error.code === "file_exists") return f.folderExists;
    return error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" });
  };

  useEffect(() => {
    let current = true;
    api<Entry[]>(`/files?${fileQuery(share, folder)}`).then(
      (entries) => {
        if (current) setFolders(entries.filter((entry) => entry.isDir).map((entry) => entry.name));
      },
      (error: unknown) => {
        if (current) setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
      },
    );
    return () => {
      current = false;
    };
  }, [share, folder, t]);

  const open = (next: string) => {
    setFailure(null);
    setFolder(next);
  };

  const create = async () => {
    const path = joinPath(folder, name.trim());
    setFailure(null);
    try {
      await api(`/files/folder?${fileQuery(share, path)}`, { method: "POST" });
      setName("");
      setFolder(path);
    } catch (error) {
      setFailure(message(error));
    }
  };

  return (
    <dialog ref={dialog} className="sheet" aria-labelledby={titleId} onCancel={onCancel}>
      <h2 id={titleId}>{title}</h2>
      {shares.length > 1 && (
        <label>
          {f.share}
          <select
            value={share}
            onChange={(e) => {
              setShare(e.target.value);
              open("");
            }}
          >
            {shares.map((candidate) => (
              <option key={candidate}>{candidate}</option>
            ))}
          </select>
        </label>
      )}
      <p className="picker-path" data-testid="picker-path">
        {displayLocation({ share, folder })}
      </p>
      <div className="picker-folders">
        {folder && (
          <button type="button" className="text-action" onClick={() => open(parentPath(folder))}>
            {f.up}
          </button>
        )}
        {folders.map((candidate) => (
          <button key={candidate} type="button" className="picker-folder" onClick={() => open(joinPath(folder, candidate))}>
            {candidate}
          </button>
        ))}
      </div>
      <div className="picker-new">
        <label>
          {f.newFolder}
          <input autoCapitalize="off" value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <button type="button" className="button" disabled={!name.trim()} onClick={() => void create()}>
          {f.create}
        </button>
      </div>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      <div className="sheet-actions">
        <button type="button" className="button" onClick={onCancel}>
          {t.action.cancel}
        </button>
        <button type="button" className="button primary" onClick={() => onPick({ share, folder })}>
          {f.useFolder}
        </button>
      </div>
    </dialog>
  );
}
