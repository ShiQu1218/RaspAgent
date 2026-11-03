import { useI18n } from "../i18n";

export function SetupTabs({ current }: { current: "agents" | "engines" }) {
  const { t } = useI18n();
  const tabs = [
    { route: "agents", label: t.agents.title },
    { route: "engines", label: t.engines.title },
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
