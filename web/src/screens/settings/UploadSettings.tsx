import { SettingsHeader } from "./SettingsHeader";
import { Button } from "../../ui/primitives";
import { useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import { fill, useI18n } from "../../i18n";
import { FolderBrowser } from "./FolderBrowser";
import type { components } from "../../api/schema";
import { displayLocation, locationForPath, shareForPath, type FileLocation, type UploadSettings as Settings } from "../files/transfer";

type LocationKey = "defaultLocation" | "cameraLocation";

// `invalid` is reported by the Hub and is not part of what gets saved.
const toSaved = ({ share, folder }: FileLocation): FileLocation => ({ share, folder });

interface Props {
  settings: Settings;
  shares: components["schemas"]["Share"][];
  onBack: () => void;
  onSaved: (settings: Settings) => void;
}

export function UploadLocations({ settings, shares, onBack, onSaved }: Props) {
  const { t } = useI18n();
  const f = t.files;
  const [draft, setDraft] = useState<Settings>(settings);
  const [folders, setFolders] = useState(shares);
  const [picking, setPicking] = useState<LocationKey | null>(null);
  const [saved, setSaved] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const change = (patch: Settings) => {
    setDraft((current) => ({ ...current, ...patch }));
    setSaved(false);
  };

  const save = async () => {
    setFailure(null);
    setSaved(false);
    const body: Settings = {
      ...draft,
      ...(draft.defaultLocation ? { defaultLocation: toSaved(draft.defaultLocation) } : {}),
      ...(draft.cameraLocation ? { cameraLocation: toSaved(draft.cameraLocation) } : {}),
    };
    try {
      const next = await api<Settings>("/settings/uploads", { method: "PUT", body });
      setDraft(next);
      onSaved(next);
      setSaved(true);
    } catch (error) {
      if (error instanceof ApiError && error.code === "invalid_upload_location") setFailure(f.locationOutside);
      else setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
    }
  };

  const pick = async (path: string) => {
    if (!picking) return;
    try {
      let location = locationForPath(path, folders);
      if (!location) {
        const added = shareForPath(path, folders);
        setFolders(await api<components["schemas"]["Share"][]>("/shares", { method: "PUT", body: [...folders, added] }));
        location = { share: added.name, folder: "" };
      }
      change({ [picking]: location });
      setPicking(null);
    } catch (error) { setFailure(error instanceof ApiError ? error.message : t.error.unreachable); }
  };

  const realPath = (key: LocationKey) => {
    const location = draft[key];
    const share = folders.find((item) => item.name === location?.share);
    if (!share) return undefined;
    return location?.folder ? share.path.replace(/[\\/]+$/, "") + "\\" + location.folder.replace(/\//g, "\\") : share.path;
  };

  const row = (key: LocationKey, label: string, testId: string) => {
    const location = draft[key];
    return (
      <div className="settings-stack" data-testid={testId}>
        <strong>{label}</strong>
        <p>{location ? displayLocation(location) : f.locationUnset}</p>
        {location?.invalid && <p className="alert">{fill(f.shareRemoved, { share: location.share })}</p>}
        <Button type="button" onClick={() => setPicking(key)}>
          {location ? f.chooseAnother : f.choose}
        </Button>
      </div>
    );
  };

  return (
    <>
      <SettingsHeader title={f.locations} onBack={onBack} />
      <div className="page settings-page">
        {row("defaultLocation", f.defaultLocation, "default-location")}
        {row("cameraLocation", f.cameraLocation, "camera-location")}
        <label className="list-row">
          <input
            type="checkbox"
            checked={draft.cameraDatedSubfolder ?? false}
            onChange={(e) => change({ cameraDatedSubfolder: e.target.checked })}
          />
          {f.datedFolder}
        </label>
        <p className="meta">{f.attachmentsNote}</p>
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {saved && (
          <p className="meta" role="status" data-testid="settings-saved">
            {f.locationsSaved}
          </p>
        )}
        <Button type="button" variant="primary" onClick={() => void save()}>
          {t.save}
        </Button>
        {picking && (
          <FolderBrowser
            title={picking === "defaultLocation" ? f.defaultLocation : f.cameraLocation}
            initialPath={realPath(picking)}
            note={t.shares.browserNote}
            onCancel={() => setPicking(null)}
            onPick={(path) => void pick(path)}
          />
        )}
      </div></>
  );
}

export function UploadSettings() {
  const { t } = useI18n();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [shares, setShares] = useState<components["schemas"]["Share"][]>([]);
  const [failure, setFailure] = useState<string | null>(null);
  useEffect(() => {
    Promise.all([api<Settings>("/settings/uploads"), api<components["schemas"]["Share"][]>("/shares")]).then(([settings, folders]) => {
      setSettings(settings); setShares(folders);
    }, () => setFailure(t.error.unreachable));
  }, [t]);
  if (settings) return <UploadLocations settings={settings} shares={shares} onSaved={setSettings} onBack={() => { location.hash = "#/settings/folders"; }} />;
  return <><SettingsHeader title={t.files.locations} back="#/settings/folders" /><div className="page">{failure && <p role="alert" className="alert">{failure}</p>}</div></>;
}
