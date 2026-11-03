import { Button, ScreenHeader } from "../../ui/primitives";
import { useDrawerButton } from "../../app/Shell";
import { useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import { fill, useI18n } from "../../i18n";
import { DestinationPicker } from "./DestinationPicker";
import { displayLocation, type FileLocation, type UploadSettings as Settings } from "../files/transfer";

type LocationKey = "defaultLocation" | "cameraLocation";

// `invalid` is reported by the Hub and is not part of what gets saved.
const toSaved = ({ share, folder }: FileLocation): FileLocation => ({ share, folder });

interface Props {
  settings: Settings;
  shares: string[];
  onBack: () => void;
  onSaved: (settings: Settings) => void;
}

export function UploadLocations({ settings, shares, onBack, onSaved }: Props) {
  const menuButton = useDrawerButton();
  const { t } = useI18n();
  const f = t.files;
  const [draft, setDraft] = useState<Settings>(settings);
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
      <ScreenHeader menuButton={menuButton} />
      <div className="page settings-page">
        <div className="settings-actions">
          <h1 className="headline">{f.locations}</h1>
          <Button type="button" onClick={onBack}>
            {f.back}
          </Button>
        </div>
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
          <DestinationPicker
            title={picking === "defaultLocation" ? f.defaultLocation : f.cameraLocation}
            shares={shares}
            initial={draft[picking] ?? { share: shares[0] ?? "", folder: "" }}
            onCancel={() => setPicking(null)}
            onPick={(location) => {
              change({ [picking]: location });
              setPicking(null);
            }}
          />
        )}
      </div></>
  );
}

export function UploadSettings() {
  const { t } = useI18n();
  const menuButton = useDrawerButton();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [shares, setShares] = useState<string[]>([]);
  const [failure, setFailure] = useState<string | null>(null);
  useEffect(() => {
    Promise.all([api<Settings>("/settings/uploads"), api<{ name: string }[]>("/shares")]).then(([settings, folders]) => {
      setSettings(settings); setShares(folders.map((item) => item.name));
    }, () => setFailure(t.error.unreachable));
  }, [t]);
  if (settings) return <UploadLocations settings={settings} shares={shares} onSaved={setSettings} onBack={() => { location.hash = "#/settings/folders"; }} />;
  return <><ScreenHeader menuButton={menuButton} /><div className="page">{failure && <p role="alert" className="alert">{failure}</p>}</div></>;
}
