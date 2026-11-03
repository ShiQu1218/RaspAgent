import type { ReactNode } from "react";
import { useI18n } from "../i18n";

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

export function Shell({ children }: { children: ReactNode }) {
  const { t, toggle } = useI18n();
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
      {children}
    </div>
  );
}
