import { Button, ScreenHeader } from "../../ui/primitives";
import { useDrawerButton } from "../../app/Shell";
import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { useI18n } from "../../i18n";

type Entry = components["schemas"]["AuditEntry"];
type Page = components["schemas"]["AuditPage"];

const PAGE_SIZE = 50;
const timeFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "medium", hourCycle: "h23" });

export function Activity() {
  const menuButton = useDrawerButton();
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
    <>
      <ScreenHeader menuButton={menuButton} />
      <div className="page settings-page">
        <h1 className="headline">{a.title}</h1>
        {failure && (
          <p role="alert" className="alert">
            {failure}
          </p>
        )}
        {entries?.length === 0 && <p className="meta">{a.empty}</p>}
        <ul className="list-group">
          {entries?.map((entry) => (
            <li className="list-row settings-stack" key={entry.id} data-testid="activity-row">
              <div className="settings-actions">
                <strong className="mono meta">{entry.operation}</strong>
                <span className="meta">{entry.result}</span>
              </div>
              <p className="meta mono">
                {entry.actorKind === "ai" ? a.ai : a.human} {entry.actorId} · {timeFormat.format(new Date(entry.at))}
              </p>
              {entry.params && Object.keys(entry.params).length > 0 && (
                <details className="disclosure">
                  <summary>{a.details}</summary>
                  <div className="code-block"><pre className="mono">{JSON.stringify(entry.params, null, 2)}</pre></div>
                </details>
              )}
            </li>
          ))}
        </ul>
        {cursor && (
          <Button type="button" onClick={() => void load(cursor)}>
            {a.older}
          </Button>
        )}
      </div></>
  );
}
