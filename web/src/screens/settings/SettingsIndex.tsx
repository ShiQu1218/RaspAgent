import { LANGUAGE_NAMES } from "./Language";
import { useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import { useLiveStatus } from "../../app/LiveStatus";
import { useDrawerButton } from "../../app/Shell";
import { useI18n, fill } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { ListGroup, ListRow, ScreenHeader } from "../../ui/primitives";

export function SettingsIndex() {
  const { t, lang } = useI18n();
  const { status } = useLiveStatus();
  const [values, setValues] = useState<Record<string, string>>({});
  // Screen capture is a plugin; without it the node answers 404 and the entry is hidden.
  const [captureMissing, setCaptureMissing] = useState(false);
  useEffect(() => {
    let current = true;
    const load = async <T,>(section: string, path: string, format: (value: T) => string) => {
      try { const value = await api<T>(path); if (current) setValues((old) => ({ ...old, [section]: format(value) })); }
      catch { if (current) setValues((old) => ({ ...old, [section]: t.settings.unavailable })); }
    };
    for (const [section, path] of [["assistants", "/agents"], ["models", "/engines"], ["folders", "/shares"], ["external-ai", "/ai-clients"]]) {
      void load(section, path, (items: unknown[]) => String(items.length));
    }
    void load("history", "/settings/history", (value: { retentionDays: number }) => value.retentionDays ? fill(t.settings.days, { days: String(value.retentionDays) }) : t.settings.forever);
    void load("updates", "/update", (value: { latestVersion?: string; hubVersion: string }) => value.latestVersion ?? value.hubVersion);
    api("/settings/capture").catch((error: unknown) => { if (current && error instanceof ApiError && error.code === "not_found") setCaptureMissing(true); });
    return () => { current = false; };
  }, [t]);
  const groups = [["assistants", "models", "topology", "folders"],["language", "computer", "capture", "updates", "history"], ["external-ai", "activity", "backup"]] as const;
  return <><ScreenHeader menuButton={useDrawerButton()} title={t.shell.settings} /><div className="page">
    {groups.map((sections, index) => <ListGroup key={index}>{sections.filter((section) => !(captureMissing && section === "capture")).map((section) => <ListRow key={section} label={t.settings.sections[section]} href={section === "topology" ? "#/topology" : `#/settings/${section}`} value={section === "language" ? LANGUAGE_NAMES[lang] : section === "computer" ? status && t.state[status.pc.state] : values[section]} detail={index === 2 ? t.agents.form.advanced : undefined} trailing={<Icon name="chevronRight" />} />)}</ListGroup>)}
  </div></>;
}
