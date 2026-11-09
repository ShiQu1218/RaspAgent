import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import { useI18n } from "../../i18n";
import { SettingsHeader } from "../settings/SettingsHeader";
import type { Peer, Topology as TopologyData } from "./model";
import { TopologyCanvas } from "./TopologyCanvas";
import { TopologyList } from "./TopologyList";
import "./topology.css";

export interface TopologyState {
  data: TopologyData | null;
  /** The owner's other nodes; only their grants for this node's assistants are edited here. */
  peers: Peer[];
  error: string | null;
  /** Refetches the topology, and the peers too after a remote grant edit. */
  reload: (withPeers?: boolean) => Promise<void>;
}

export function useTopology(): TopologyState {
  const { t } = useI18n();
  const [data, setData] = useState<TopologyData | null>(null);
  const [peers, setPeers] = useState<Peer[]>([]);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(
    async (withPeers: boolean) => {
      try {
        const [topology, others] = await Promise.all([
          // Computer 1 is the unscoped URL; the topology spans every computer.
          api<TopologyData>("/topology", { computer: 1 }),
          // Peers are extra: a failure shows this computer alone, with no error.
          withPeers ? api<Peer[]>("/peers", { computer: 1 }).catch(() => []) : null,
        ]);
        if (others) setPeers(Array.isArray(others) ? others : []);
        setData(topology);
        setError(null);
      } catch (failure) {
        setError(failure instanceof ApiError ? failure.message : t.error.unreachable);
      }
    },
    [t],
  );
  // Most edits only change this node, so reloads skip the slower peer fetch unless asked.
  const reload = useCallback((withPeers = false) => load(withPeers), [load]);
  useEffect(() => {
    void load(true);
  }, [load]);
  return { data, peers, error, reload };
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
