import type { ReactNode } from "react";
import { useI18n } from "../../i18n";
import { Button, Disclosure } from "../../ui/primitives";
export function ApprovalCard({ title, parameters, note, choices, disabled, onChoose }: {
  title: string; parameters?: unknown; note?: ReactNode; choices: { id: string; name: string; kind?: string }[]; disabled?: boolean; onChoose: (id: string) => void;
}) {
  const { t } = useI18n();
  return <section className="approval-card" data-testid="prompt-card" aria-label={t.session.promptLabel}>
    <div className="approval-card-label">{t.shell.needsApproval}</div><p className="approval-card-summary">{title}</p>
    {parameters != null && <Disclosure summary={t.work.details}><pre className="mono" data-testid="prompt-parameters">{typeof parameters === "string" ? parameters : JSON.stringify(parameters, null, 2)}</pre></Disclosure>}
    {note}<div className="approval-card-actions">{choices.map((choice) => <Button key={choice.id} variant={choice.kind === "allow_once" ? "primary" : "secondary"} disabled={disabled} onClick={() => onChoose(choice.id)}>{choice.name}</Button>)}</div>
  </section>;
}
