import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { SetupTabs } from "../app/SetupTabs";
import { useI18n } from "../i18n";

type Entry = components["schemas"]["AuditEntry"];
type Page = components["schemas"]["AuditPage"];

const PAGE_SIZE = 50;
const timeFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "medium", hourCycle: "h23" });

export function Activity() {
  const { t } = useI18n();
  const a = t.activity;
  const [entries, setEntries] = useState<Entry[] | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);

  const load = useCallback(
    async (from: string | null) => {
      try {
        const query = new URLSearchParams({ limit: String(PAGE_SIZE), ...(from ? { cursor: from } : {}) });
        const page = await api<Page>(`/audit?${query}`);
        setEntries((current) => (from ? [...(current ?? []), ...page.entries] : page.entries));
        setCursor(page.nextCursor ?? null);
      } catch (error) {
        setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
      }
    },
    [t],
  );

  useEffect(() => {
    void load(null);
  }, [load]);

  return (
    <main className="screen">
      <SetupTabs current="activity" />
      <h1 className="screen-title">{a.title}</h1>
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {entries?.length === 0 && <p className="empty">{a.empty}</p>}
      <ul className="rows">
        {entries?.map((entry) => (
          <li className="row activity" key={entry.id} data-testid="activity-row">
            <div className="row-head">
              <strong className="row-command">{entry.operation}</strong>
              <span className="muted">{entry.result}</span>
            </div>
            <p className="muted file-meta">
              {entry.actorKind === "ai" ? a.ai : a.human} {entry.actorId} · {timeFormat.format(new Date(entry.at))}
            </p>
            {entry.params && Object.keys(entry.params).length > 0 && (
              <details className="thought">
                <summary>{a.details}</summary>
                <pre className="command">{JSON.stringify(entry.params, null, 2)}</pre>
              </details>
            )}
          </li>
        ))}
      </ul>
      {cursor && (
        <button type="button" className="button" onClick={() => void load(cursor)}>
          {a.older}
        </button>
      )}
    </main>
  );
}
