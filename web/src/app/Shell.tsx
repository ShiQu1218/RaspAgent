import { useEffect, useState, type ReactNode } from "react";
import { fill, useI18n } from "../i18n";
import { wizardFinished, wizardStep } from "../screens/Setup/progress";
import { useLiveStatus } from "./LiveStatus";

export type Route = "home" | "setup" | "engines" | "agents" | "shares" | "ai" | "activity" | "approvals" | "welcome" | "chat" | "files";
const NAV = ["home", "setup", "chat", "files"] as const;
const SETUP_ROUTES: Route[] = ["setup", "engines", "agents", "shares", "ai", "activity"];
const ROUTES: Route[] = ["home", ...SETUP_ROUTES, "approvals", "welcome", "chat", "files"];

function currentRoute(): Route {
  const name = location.hash.replace(/^#\//, "");
  return ROUTES.find((route) => route === name) ?? "home";
}

export function useRoute(): Route {
  const [route, setRoute] = useState(currentRoute);
  useEffect(() => {
    const onChange = () => setRoute(currentRoute());
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return route;
}

function Mark() {
  // A raspberry drawn as its drupelets: the product's name as its symbol.
  const drupelets = [
    [8, 5],
    [14, 5],
    [5, 10],
    [11, 10],
    [17, 10],
    [8, 15],
    [14, 15],
    [11, 20],
  ];
  return (
    <svg viewBox="0 0 22 24" width="20" height="22" aria-hidden="true">
      {drupelets.map(([cx, cy]) => (
        <circle key={`${cx}-${cy}`} cx={cx} cy={cy} r="3" fill="#c8375f" />
      ))}
    </svg>
  );
}

export function Shell({ route, children }: { route: Route; children: ReactNode }) {
  const { t, toggle } = useI18n();
  const pending = useLiveStatus().status?.pendingApprovals ?? 0;
  return (
    <div className="shell">
      <header className="topbar">
        <span className="brand">
          <Mark />
          {t.product}
        </span>
        <button type="button" className="text-button" onClick={toggle}>
          {t.otherLanguage}
        </button>
      </header>
      {pending > 0 && route !== "approvals" && (
        <a className="pending-banner" href="#/approvals" data-testid="pending-approvals">
          {fill(t.approvals.banner, { count: String(pending) })}
        </a>
      )}
      {wizardStep() && !wizardFinished() && route !== "welcome" && (
        <a className="resume-banner" href="#/welcome" data-testid="setup-resume">
          {t.wizard.resume}
        </a>
      )}
      {children}
      <nav className="bottom-nav" aria-label={t.product}>
        {NAV.map((name) => (
          <a
            key={name}
            href={`#/${name}`}
            aria-current={route === name || (name === "setup" && SETUP_ROUTES.includes(route)) ? "page" : undefined}
          >
            <span>{t.nav[name]}</span>
          </a>
        ))}
      </nav>
    </div>
  );
}
