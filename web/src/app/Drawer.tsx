import { useEffect, useState, type MouseEvent } from "react";
import { api } from "../api/client";
import type { components } from "../api/schema";
import { useI18n } from "../i18n";
import { wizardFinished, wizardStep } from "../screens/Setup/progress";
import { Icon } from "../ui/Icon";
import { StatusDot, type Tone } from "../ui/primitives";
import { useLiveStatus } from "./LiveStatus";
import { workHref, type Route } from "./routes";

type AgentSession = components["schemas"]["AgentSession"];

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
  const [tasks, setTasks] = useState<AgentSession[]>([]);
  const pending = status?.pendingApprovals ?? 0;

  useEffect(() => {
    let current = true;
    api<AgentSession[]>("/sessions").then(
      (next) => {
        if (current) setTasks(next);
      },
      // The drawer stays usable when the task list cannot load.
      () => undefined,
    );
    return () => {
      current = false;
    };
  }, [route.name, route.params[0]]);

  const onClick = (event: MouseEvent) => {
    if ((event.target as Element).closest("a")) onNavigate();
  };
  const current = (name: Route["name"]) => (route.name === name ? "page" : undefined);

  return (
    // Links close the overlay through one handler rather than one per link.
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions
    <nav className="drawer-panel" aria-label={t.product} onClick={onClick}>
      <div className="drawer-brand">
        <Mark />
        <span className="drawer-brand-name">{t.product}</span>
        <StatusDot tone={computerTone(status?.pc.state)} />
      </div>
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
      {tasks.length > 0 && <div className="drawer-group-title">{t.shell.inProgress}</div>}
      {tasks.map((task) => (
        <a
          key={task.id}
          className="drawer-link"
          href={workHref(task.id)}
          aria-current={route.name === "work" && route.params[0] === task.id ? "page" : undefined}
        >
          <span className="drawer-link-label">{task.agentName}</span>
          {task.state === "waiting" && <span className="count-pill">{t.shell.needsApproval}</span>}
        </a>
      ))}
      <div className="drawer-spacer" />
      <a className="drawer-link" href="#/settings" aria-current={current("settings")} data-testid="nav-settings">
        <Icon name="settings" />
        <span className="drawer-link-label">{t.shell.settings}</span>
      </a>
    </nav>
  );
}
