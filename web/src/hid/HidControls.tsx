import { useState } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { useI18n } from "../i18n";
import { Alert, Button } from "../ui/primitives";
import "./hid.css";

export type HidSettings = components["schemas"]["HidSettings"];
export type HidStatus = components["schemas"]["HidStatus"];
export type MouseMode = "left" | "right" | "double" | "move";

const QUICK_KEYS: { label: string; key: string; modifiers?: ("ctrl" | "shift" | "alt" | "meta")[] }[] = [
  { label: "Esc", key: "Escape" },
  { label: "Tab", key: "Tab" },
  { label: "Enter", key: "Enter" },
  { label: "⌫", key: "Backspace" },
  { label: "Del", key: "Delete" },
  { label: "F2", key: "F2" },
  { label: "F12", key: "F12" },
  { label: "↑", key: "Up" },
  { label: "↓", key: "Down" },
  { label: "←", key: "Left" },
  { label: "→", key: "Right" },
  { label: "Ctrl+Alt+Del", key: "Delete", modifiers: ["ctrl", "alt"] },
  { label: "Win+L", key: "l", modifiers: ["meta"] },
];

export function HidControls({
  computerId,
  mouseMode,
  onMouseMode,
  onScroll,
}: {
  computerId?: number;
  mouseMode?: MouseMode;
  onMouseMode?: (mode: MouseMode) => void;
  onScroll?: (wheel: number) => void;
}) {
  const { t } = useI18n();
  const [text, setText] = useState("");
  const [masked, setMasked] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const run = async (path: string, body?: unknown) => {
    setBusy(true);
    setError(null);
    try {
      await api(path, { method: "POST", body, computer: computerId });
    } catch (err) {
      const code = err instanceof ApiError ? err.code : "network";
      const states = t.hid.states as Record<string, string>;
      setError(states[code] ?? t.error.unreachable);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="hid-panel" data-testid="hid-controls">
      <div className="hid-toolbar">
        <Button variant="primary" disabled={busy} onClick={() => void run("/hid/mouse", { action: "click_here", button: "left", x: 0, y: 0 })}>
          {t.hid.clickLeftNow}
        </Button>
        <Button disabled={busy} onClick={() => void run("/hid/mouse", { action: "click_here", button: "right", x: 0, y: 0 })}>
          {t.hid.clickRightNow}
        </Button>
        <Button disabled={busy} onClick={() => void run("/hid/mouse", { action: "double_click_here", button: "left", x: 0, y: 0 })}>
          {t.hid.clickDoubleNow}
        </Button>
        {onScroll && (
          <>
            <Button disabled={busy} onClick={() => onScroll(3)}>{t.hid.scrollUp}</Button>
            <Button disabled={busy} onClick={() => onScroll(-3)}>{t.hid.scrollDown}</Button>
          </>
        )}
      </div>
      {mouseMode && onMouseMode && (
        <div className="hid-toolbar">
          <span className="meta">{t.hid.tapModeLabel}</span>
          {(["left", "right", "double", "move"] as const).map((mode) => (
            <Button
              key={mode}
              variant={mouseMode === mode ? "primary" : "secondary"}
              onClick={() => onMouseMode(mode)}
            >
              {t.hid.modes[mode]}
            </Button>
          ))}
        </div>
      )}
      <div className="hid-keys">
        {QUICK_KEYS.map((item) => (
          <Button
            key={item.label}
            disabled={busy}
            onClick={() => void run("/hid/key", { steps: [{ key: item.key, modifiers: item.modifiers }] })}
          >
            {item.label}
          </Button>
        ))}
        <Button variant="danger" onClick={() => void run("/hid/release")}>
          {t.hid.release}
        </Button>
      </div>
      <form
        className="hid-text-form"
        onSubmit={(event) => {
          event.preventDefault();
          const value = text;
          if (!value) return;
          setText("");
          void run("/hid/text", { text: value });
        }}
      >
        <input
          className="input"
          type={masked ? "password" : "text"}
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder={t.hid.textPlaceholder}
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          disabled={busy}
        />
        <Button type="button" variant={masked ? "primary" : "secondary"} aria-pressed={masked} onClick={() => setMasked((v) => !v)}>
          {t.hid.hideText}
        </Button>
        <Button type="submit" variant="primary" disabled={busy || !text}>
          {t.hid.sendText}
        </Button>
      </form>
      <p className="meta">{t.hid.imeHint}</p>
      {error && <Alert tone="danger">{error}</Alert>}
    </div>
  );
}
