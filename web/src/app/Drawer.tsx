import { ComputerPicker } from "./ComputerPicker";
import { useEffect, useRef, useState, type MouseEvent } from "react";
import { api } from "../api/client";
import type { components } from "../api/schema";
import { fill, useI18n } from "../i18n";
import { wizardFinished, wizardStep } from "../screens/Setup/progress";
import { Icon } from "../ui/Icon";
import { StatusDot, type Tone } from "../ui/primitives";
import { useLiveStatus } from "./LiveStatus";
import { workHref, type Route } from "./routes";
import { hasEnded, workChanged } from "../screens/work/data";
import { stopModel } from "../screens/work/modelStream";
import { startedSessions } from "../screens/work/useSendTask";
import { Sheet } from "../ui/Sheet";
import { Button, IconButton } from "../ui/primitives";

type Work = components["schemas"]["WorkRecord"];
type WorkPage = components["schemas"]["WorkPage"];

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
    <svg viewBox="0 0 22 24" width="18" height="20" aria-hidden="true">
      {drupelets.map(([cx, cy]) => (
        <circle key={`${cx}-${cy}`} cx={cx} cy={cy} r="3" fill="var(--accent-text)" />
      ))}
    </svg>
  );
}

function computerTone(state: string | undefined): Tone {
  if (state === "online-ready") return "ok";
  if (state === "waking" || state === "shutting-down" || state === "online-no-session") return "warn";
  if (state === "wake-timeout" || state === "incompatible") return "danger";
  return "neutral";
}

export function DrawerContent({ route, onNavigate }: { route: Route; onNavigate: () => void }) {
  const { t } = useI18n();
  const { status } = useLiveStatus();
  const [tasks, setTasks] = useState<Work[]>([]);
  const [nextBefore, setNextBefore] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const pageCount = useRef(1);
  const generation = useRef(0);
  const [removing, setRemoving] = useState<Work | null>(null);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const pending = status?.pendingApprovals ?? 0;

  useEffect(() => {
    let current = true;
    pageCount.current = 1;
    generation.current++;
    setLoading(false);
    const refresh = async () => {
      const request = ++generation.current;
      const items: Work[] = [];
      let before: string | null = null;
      try {
        for (let page = 0; page < pageCount.current; page++) {
          const next: WorkPage = await api(`/work?limit=30${before ? `&before=${encodeURIComponent(before)}` : ""}`);
          items.push(...next.items); before = next.nextBefore;
          if (!before) break;
        }
        if (current && request === generation.current) { setTasks(items); setNextBefore(before); }
      } catch { /* The navigation stays usable when history is unavailable. */ }
    };
    void refresh();
    window.addEventListener("work-changed", refresh);
    const timer = setInterval(() => void refresh(), 15000);
    return () => {
      current = false;
      window.removeEventListener("work-changed", refresh);
      clearInterval(timer);
    };
  }, [route.name, route.params[0]]);

  const showMore = async () => {
    if (!nextBefore || loading) return;
    setLoading(true);
    const request = ++generation.current;
    try {
      const page = await api<WorkPage>(`/work?limit=30&before=${encodeURIComponent(nextBefore)}`);
      if (request !== generation.current) return;
      setTasks((current) => [...current, ...page.items.filter((item) => !current.some((task) => task.id === item.id))]);
      setNextBefore(page.nextBefore);
      pageCount.current++;
    } finally { setLoading(false); }
  };

  const remove = async (task: Work) => {
    setDeleting(true); setRemoveError(null);
    try {
      await api(`/work/${encodeURIComponent(task.id)}`, { method: "DELETE" });
      stopModel(task.id); startedSessions.delete(task.id); setRemoving(null);
      if (route.name === "work" && route.params[0] === task.id) { location.hash = "#/"; onNavigate(); }
      workChanged();
    } catch (error) { setRemoveError(error instanceof Error ? error.message : t.error.unreachable); }
    finally { setDeleting(false); }
  };
  const taskName = (task: Work) => task.title || task.agentName;

  const onClick = (event: MouseEvent) => {
    if ((event.target as Element).closest("a")) onNavigate();
  };
  const current = (name: Route["name"]) => (route.name === name ? "page" : undefined);

  return (
    // Links close the overlay through one handler rather than one per link.
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions
    <nav className="drawer-panel" aria-label={t.product} onClick={onClick}>
      <div className="drawer-scroll">
        <div className="drawer-brand">
          <Mark />
          <span className="drawer-brand-name">{t.product}</span>
          <StatusDot tone={computerTone(status?.pc.state)} />
        </div>
        <ComputerPicker />
        <a className="drawer-link primary" href="#/" data-testid="nav-new">
          <Icon name="plus" />
          <span className="drawer-link-label">{t.shell.newTask}</span>
        </a>
        <a className="drawer-link" href="#/files" aria-current={current("files")} data-testid="nav-files">
          <Icon name="folder" />
          <span className="drawer-link-label">{t.shell.files}</span>
        </a>
        <a className="drawer-link" href="#/computer" aria-current={current("computer")} data-testid="nav-computer">
          <Icon name="computer" />
          <span className="drawer-link-label">{t.shell.computer}</span>
        </a>
        {pending > 0 && (
          <a className="drawer-link" href="#/approvals" aria-current={current("approvals")} data-testid="pending-approvals">
            <Icon name="approval" />
            <span className="drawer-link-label">{t.shell.needsApproval}</span>
            <span className="count-pill">{pending}</span>
          </a>
        )}
        {wizardStep() && !wizardFinished() && (
          <a className="drawer-link" href="#/welcome" data-testid="setup-resume">
            <Icon name="chevronRight" />
            <span className="drawer-link-label">{t.wizard.resume}</span>
          </a>
        )}
        {[false, true].map((ended) => <div key={String(ended)}>
          {tasks.some((task) => (hasEnded(task) || (task.kind === "model" && task.state !== "working")) === ended) && <div className="drawer-group-title">{ended ? t.shell.recent : t.shell.inProgress}</div>}
          {tasks.filter((task) => (hasEnded(task) || (task.kind === "model" && task.state !== "working")) === ended).map((task) => (
            <div key={task.id} className="drawer-task">
              <a
                className="drawer-link"
                href={workHref(task.id)}
                aria-current={route.name === "work" && route.params[0] === task.id ? "page" : undefined}
              >
                <span className="drawer-link-label" title={task.title}>{taskName(task)}</span>
                {task.state === "waiting" && <span className="count-pill" aria-label={t.shell.needsApproval}>1</span>}
              </a>
              <IconButton icon="trash" label={t.history.delete} aria-label={`${t.history.delete}: ${taskName(task)}`} onClick={() => { setRemoveError(null); setRemoving(task); }} />
            </div>
          ))}
        </div>)}
        {nextBefore && <Button variant="ghost" disabled={loading} onClick={() => void showMore().catch(() => undefined)}>{t.work.showMore}</Button>}
      </div>
      <div className="drawer-footer">
        <a className="drawer-link" href="#/settings" aria-current={current("settings")} data-testid="nav-settings">
          <Icon name="settings" />
          <span className="drawer-link-label">{t.shell.settings}</span>
        </a>
      </div>
      {removing && <Sheet title={t.history.delete} onClose={() => setRemoving(null)}>
        <p>{fill(t.history.deleteBody, { title: taskName(removing) })}</p>
        {removeError && <p className="alert" role="alert">{removeError}</p>}
        <div className="sheet-actions">
          <Button disabled={deleting} onClick={() => setRemoving(null)}>{t.action.cancel}</Button>
          <Button variant="danger" disabled={deleting} onClick={() => void remove(removing)}>{t.history.delete}</Button>
        </div>
      </Sheet>}
    </nav>
  );
}
