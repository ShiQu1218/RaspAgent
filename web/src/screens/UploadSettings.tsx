import { useState } from "react";
import { api, ApiError } from "../api/client";
import { fill, useI18n } from "../i18n";
import { DestinationPicker } from "./files/DestinationPicker";
import { displayLocation, type FileLocation, type UploadSettings as Settings } from "./files/transfer";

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
      <div className="location-row" data-testid={testId}>
        <strong>{label}</strong>
        <p>{location ? displayLocation(location) : f.locationUnset}</p>
        {location?.invalid && <p className="error-text">{fill(f.shareRemoved, { share: location.share })}</p>}
        <button type="button" className="text-action" onClick={() => setPicking(key)}>
          {location ? f.chooseAnother : f.choose}
        </button>
      </div>
    );
  };

  return (
    <main className="screen">
      <div className="screen-head">
        <h1 className="screen-title">{f.locations}</h1>
        <button type="button" className="text-button" onClick={onBack}>
          {f.back}
        </button>
      </div>
      {row("defaultLocation", f.defaultLocation, "default-location")}
      {row("cameraLocation", f.cameraLocation, "camera-location")}
      <label className="check-row">
        <input
          type="checkbox"
          checked={draft.cameraDatedSubfolder ?? false}
          onChange={(e) => change({ cameraDatedSubfolder: e.target.checked })}
        />
        {f.datedFolder}
      </label>
      <p className="muted">{f.attachmentsNote}</p>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {saved && (
        <p className="success" role="status" data-testid="settings-saved">
          {f.locationsSaved}
        </p>
      )}
      <button type="button" className="button primary" onClick={() => void save()}>
        {t.save}
      </button>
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
    </main>
  );
}
