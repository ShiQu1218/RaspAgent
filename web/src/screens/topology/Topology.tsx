import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import { useI18n } from "../../i18n";
import { SettingsHeader } from "../settings/SettingsHeader";
import type { Topology as TopologyData } from "./model";
import { TopologyCanvas } from "./TopologyCanvas";
import { TopologyList } from "./TopologyList";
import "./topology.css";

export interface TopologyState {
  data: TopologyData | null;
  error: string | null;
  reload: () => Promise<void>;
}

export function useTopology(): TopologyState {
  const { t } = useI18n();
  const [data, setData] = useState<TopologyData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const reload = useCallback(async () => {
    try {
      // Computer 1 is the unscoped URL; the topology spans every computer.
      setData(await api<TopologyData>("/topology", { computer: 1 }));
      setError(null);
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : t.error.unreachable);
    }
  }, [t]);
  useEffect(() => {
    void reload();
  }, [reload]);
  return { data, error, reload };
}

const DESKTOP = "(min-width: 900px)";

function useDesktop(): boolean {
  const [desktop, setDesktop] = useState(() => matchMedia(DESKTOP).matches);
  useEffect(() => {
    const query = matchMedia(DESKTOP);
    const onChange = () => setDesktop(query.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, []);
  return desktop;
}

/** The editor on a desktop; a read-only list on a phone, where dragging is rarely the job. */
export function Topology() {
  const { t } = useI18n();
  const state = useTopology();
  const desktop = useDesktop();
  if (desktop) return <TopologyCanvas {...state} />;
  return (
    <>
      <SettingsHeader title={t.settings.sections.topology} />
      <div className="page">
        <TopologyList {...state} />
      </div>
    </>
  );
}
