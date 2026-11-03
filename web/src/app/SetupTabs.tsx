import { useI18n } from "../i18n";

export function SetupTabs({ current }: { current: "agents" | "engines" | "shares" | "ai" | "activity" }) {
  const { t } = useI18n();
  const tabs = [
    { route: "agents", label: t.agents.title },
    { route: "engines", label: t.engines.title },
    { route: "shares", label: t.shares.title },
    { route: "ai", label: t.ai.title },
    { route: "activity", label: t.activity.title },
  ];
  return (
    <nav className="tabs" aria-label={t.nav.setup}>
      {tabs.map((tab) => (
        <a key={tab.route} href={`#/${tab.route}`} aria-current={current === tab.route ? "page" : undefined}>
          {tab.label}
        </a>
      ))}
    </nav>
  );
}
