import { useState } from "react";
import { useI18n } from "../../i18n";
import { Button } from "../../ui/primitives";
import type { Item } from "./sessionState";
export function ToolSteps({ items }: { items: Extract<Item, { type: "tool" }>[] }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  return <div><ul className="tool-steps">{(expanded ? items : items.slice(0, 3)).map((item) => <li key={item.id} data-testid="tool-line">
    <details><summary className="tool-step" data-state={item.status === "completed" ? "done" : item.status === "failed" ? "failed" : "running"}>{item.title} · {item.status === "completed" ? t.session.toolDone : item.status === "failed" ? t.session.toolFailed : t.session.toolRunning}</summary>
    {item.detail != null && <pre className="mono">{typeof item.detail === "string" ? item.detail : JSON.stringify(item.detail, null, 2)}</pre>}</details>
  </li>)}</ul>{items.length > 3 && <Button variant="ghost" onClick={() => setExpanded(!expanded)}>{expanded ? t.work.showLess : t.work.showMore}</Button>}</div>;
}
