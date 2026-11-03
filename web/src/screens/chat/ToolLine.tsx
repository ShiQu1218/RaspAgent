import { useI18n } from "../../i18n";

export function ToolLine({ title, status }: { title: string; status: string }) {
  const { t } = useI18n();
  const s = t.session;
  const word = status === "completed" ? s.toolDone : status === "failed" ? s.toolFailed : s.toolRunning;
  return (
    <p className={`tool-line tool-${status}`} data-testid="tool-line">
      <span className="tool-title">{title}</span>
      <span className="tool-status">{word}</span>
    </p>
  );
}
