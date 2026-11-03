import type { ReactNode } from "react";
import { useI18n } from "../../i18n";

export interface PromptChoice {
  id: string;
  name: string;
  kind?: string;
}

interface Props {
  title: string;
  /** Shown in full, because the person is deciding on exactly this. Omitted for plain questions. */
  parameters?: unknown;
  note?: ReactNode;
  choices: PromptChoice[];
  disabled?: boolean;
  onChoose: (id: string) => void;
}

function display(parameters: unknown): string {
  return typeof parameters === "string" ? parameters : JSON.stringify(parameters, null, 2);
}

export function PromptCard({ title, parameters, note, choices, disabled, onChoose }: Props) {
  const { t } = useI18n();
  return (
    <section className="prompt-card" data-testid="prompt-card" aria-label={t.session.promptLabel}>
      <strong>{title}</strong>
      {parameters !== undefined && parameters !== null && (
        <pre className="command prompt-parameters" data-testid="prompt-parameters">
          {display(parameters)}
        </pre>
      )}
      {note}
      <div className="prompt-choices">
        {choices.map((choice) => (
          <button
            key={choice.id}
            type="button"
            className={choice.kind === "allow_once" ? "button primary" : "button"}
            disabled={disabled}
            onClick={() => onChoose(choice.id)}
          >
            {choice.name}
          </button>
        ))}
      </div>
    </section>
  );
}
