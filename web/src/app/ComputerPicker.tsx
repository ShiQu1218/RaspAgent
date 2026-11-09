import { useEffect, useState } from "react";
import { api, selectedComputer } from "../api/client";
import type { components } from "../api/schema";
import { useI18n } from "../i18n";
import { computerLabel } from "../screens/topology/model";

type Computer = components["schemas"]["Computer"];

export function ComputerPicker() {
  const { t } = useI18n();
  const [computers, setComputers] = useState<Computer[]>([]);
  useEffect(() => {
    let active = true;
    const refresh = async () => {
      try { const list = await api<Computer[]>("/computers"); if (active) setComputers(list); }
      catch { /* Keep the current selection if the Hub is temporarily unavailable. */ }
    };
    void refresh();
    const timer = setInterval(() => void refresh(), 15000);
    return () => { active = false; clearInterval(timer); };
  }, []);
  if (!computers.length) return null;
  return <label className="computer-picker">{t.computers.select}
    <select aria-label={t.computers.select} value={selectedComputer()} onChange={(event) => {
      const url = new URL(location.href);
      url.searchParams.set("computer", event.target.value);
      url.hash = "#/";
      location.assign(url.href);
    }}>
      {computers.map((computer) => <option key={computer.id} value={computer.id}>{computerLabel(computer)}</option>)}
    </select>
  </label>;
}
