import { useEffect, useId, useRef, useState, type ButtonHTMLAttributes, type ReactElement, type ReactNode } from "react";
import { Icon, type IconName } from "./Icon";

type ButtonVariant = "secondary" | "primary" | "ghost" | "danger";

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  block?: boolean;
  /** Renders a link that looks the same as the button. */
  href?: string;
}

function buttonClass(variant: ButtonVariant, block: boolean | undefined) {
  return ["btn", variant !== "secondary" && `btn-${variant}`, block && "btn-block"].filter(Boolean).join(" ");
}

export function Button({ variant = "secondary", block, href, children, type = "button", ...rest }: ButtonProps) {
  if (href) {
    return (
      <a className={buttonClass(variant, block)} href={href} data-testid={rest["data-testid" as keyof typeof rest] as string | undefined}>
        {children}
      </a>
    );
  }
  return (
    <button type={type} className={buttonClass(variant, block)} {...rest}>
      {children}
    </button>
  );
}

interface IconButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  icon: IconName;
  label: string;
}

export function IconButton({ icon, label, type = "button", ...rest }: IconButtonProps) {
  return (
    <button type={type} className="icon-btn" aria-label={label} title={label} {...rest}>
      <Icon name={icon} />
    </button>
  );
}

export type Tone = "neutral" | "ok" | "warn" | "danger";

export function StatusDot({ tone = "neutral" }: { tone?: Tone }) {
  return <span className="status-dot" data-tone={tone} aria-hidden="true" />;
}

export function Alert({ tone = "neutral", children }: { tone?: Tone; children: ReactNode }) {
  return (
    <p className="alert" data-tone={tone} role={tone === "danger" ? "alert" : "status"}>
      {children}
    </p>
  );
}

export function Gauge({ label, percent, value }: { label: string; percent: number; value: string }) {
  const clamped = Math.min(100, Math.max(0, percent));
  return (
    <div className="gauge" data-tone={clamped >= 90 ? "danger" : "neutral"}>
      <span>{label}</span>
      <div className="gauge-track" role="meter" aria-label={label} aria-valuenow={clamped} aria-valuemin={0} aria-valuemax={100}>
        <div className="gauge-fill" style={{ transform: `scaleX(${clamped / 100})` }} />
      </div>
      <span className="gauge-value">{value}</span>
    </div>
  );
}

export function ListGroup({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section>
      {title && <h2 className="section-title">{title}</h2>}
      <ul className="list-group">{children}</ul>
    </section>
  );
}

interface ListRowProps {
  label: ReactNode;
  detail?: ReactNode;
  value?: ReactNode;
  leading?: ReactNode;
  trailing?: ReactNode;
  href?: string;
  onClick?: () => void;
  testId?: string;
}

export function ListRow({ label, detail, value, leading, trailing, href, onClick, testId }: ListRowProps) {
  const content = (
    <>
      {leading}
      <span className="list-row-main">
        <span>{label}</span>
        {detail && <span className="list-row-detail">{detail}</span>}
      </span>
      {value && <span className="list-row-value">{value}</span>}
      {trailing}
    </>
  );
  return (
    <li>
      {href ? (
        <a className="list-row" href={href} data-testid={testId}>
          {content}
        </a>
      ) : onClick ? (
        <button type="button" className="list-row" onClick={onClick} data-testid={testId}>
          {content}
        </button>
      ) : (
        <div className="list-row" data-testid={testId}>
          {content}
        </div>
      )}
    </li>
  );
}

interface FieldProps {
  label: string;
  hint?: string;
  error?: string;
  children: ReactNode;
}

/** Wraps one control in a label; give the control the `input` class. */
export function Field({ label, hint, error, children }: FieldProps) {
  return (
    <label className="field">
      <span className="field-label">{label}</span>
      {children}
      {hint && <span className="field-hint">{hint}</span>}
      {error && (
        <span className="field-error" role="alert">
          {error}
        </span>
      )}
    </label>
  );
}

export function Disclosure({ summary, children, testId }: { summary: string; children: ReactNode; testId?: string }) {
  return (
    <details className="disclosure" data-testid={testId}>
      <summary>{summary}</summary>
      {children}
    </details>
  );
}

export interface MenuItem {
  label: string;
  onSelect?: () => void;
  href?: string;
  danger?: boolean;
  testId?: string;
}

export function Menu({ label, items, icon = "more" }: { label: string; items: MenuItem[]; icon?: IconName }) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const listId = useId();

  useEffect(() => {
    if (!open) return;
    const onPointer = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      root.current?.querySelector("button")?.focus();
    };
    document.addEventListener("pointerdown", onPointer);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onPointer);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div className="menu" ref={root}>
      <IconButton icon={icon} label={label} aria-expanded={open} aria-controls={listId} onClick={() => setOpen(!open)} />
      {open && (
        <div className="menu-list" id={listId}>
          {items.map((item) =>
            item.href ? (
              <a key={item.label} className="menu-item" href={item.href} data-testid={item.testId} onClick={() => setOpen(false)}>
                {item.label}
              </a>
            ) : (
              <button
                key={item.label}
                type="button"
                className="menu-item"
                data-tone={item.danger ? "danger" : undefined}
                data-testid={item.testId}
                onClick={() => {
                  setOpen(false);
                  item.onSelect?.();
                }}
              >
                {item.label}
              </button>
            ),
          )}
        </div>
      )}
    </div>
  );
}

interface ScreenHeaderProps {
  title?: string;
  subtitle?: string;
  /** Replaces the drawer button, for example a back link on a form. */
  leading?: ReactElement;
  menuButton?: ReactElement | null;
  actions?: ReactNode;
  ruled?: boolean;
  testId?: string;
}

export function ScreenHeader({ title, subtitle, leading, menuButton, actions, ruled, testId }: ScreenHeaderProps) {
  return (
    <header className={ruled ? "screen-header ruled" : "screen-header"} data-testid={testId}>
      {leading ?? menuButton}
      <div className="screen-header-title">
        {title && <h1 style={{ font: "inherit", margin: 0 }}>{title}</h1>}
        {subtitle && <span className="screen-header-subtitle">{subtitle}</span>}
      </div>
      {actions}
    </header>
  );
}

export function Tabs({ label, items }: { label: string; items: { label: string; href: string; current: boolean; testId?: string }[] }) {
  return (
    <nav className="tabs" aria-label={label}>
      {items.map((item) => (
        <a key={item.href} className="tab" href={item.href} aria-current={item.current ? "page" : undefined} data-testid={item.testId}>
          {item.label}
        </a>
      ))}
    </nav>
  );
}

export function Tile({ icon, label, disabled, onClick, testId }: { icon: IconName; label: string; disabled?: boolean; onClick: () => void; testId?: string }) {
  return (
    <button type="button" className="send-tile" disabled={disabled} onClick={onClick} data-testid={testId}>
      <Icon name={icon} size={24} />
      {label}
    </button>
  );
}

export function TransferBar({ percent, state }: { percent: number; state: "sending" | "done" | "failed" }) {
  return (
    <div className="transfer-track" role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100}>
      <div className="transfer-fill" data-state={state} style={{ transform: `scaleX(${percent / 100})` }} />
    </div>
  );
}
