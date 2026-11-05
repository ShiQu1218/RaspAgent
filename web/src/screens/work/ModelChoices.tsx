import { useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { ListGroup, ListRow } from "../../ui/primitives";
import { thinkingName } from "./assistantModels";
import type { ConfigOption } from "./sessionState";

const VISIBLE_MODELS = 4;
const isAutomatic = (value: string) => !value || value === "default";

export function SelectedMark() {
  const { t } = useI18n();
  return <span className="choice-selected" role="img" aria-label={t.chat.selected}><Icon name="check" /></span>;
}

/** One tap chooses a model. Older versions wait behind "more" so the everyday choices read at a glance. */
export function ModelChoices({ option, value, disabled, onPick }: { option: ConfigOption; value: string; disabled?: boolean; onPick: (value: string, name: string) => void }) {
  const { t } = useI18n();
  const automatic = option.options.find((choice) => isAutomatic(choice.value));
  const choices = option.options.filter((choice) => !isAutomatic(choice.value));
  const visible = choices.filter((choice, index) => index < VISIBLE_MODELS || choice.value === value);
  const rest = choices.filter((choice) => !visible.includes(choice));
  const pick = (next: string, name: string) => { if (!disabled) onPick(next, name); };
  // An empty hint keeps the assistant's own description, which arrives in English.
  const hints: Record<string, string | undefined> = t.chat.modelHints;
  const row = (choice: ConfigOption["options"][number]) => <ListRow key={choice.value} testId="assistant-model-choice" label={choice.name} detail={hints[choice.value] || choice.description} trailing={choice.value === value ? <SelectedMark /> : undefined} onClick={() => pick(choice.value, choice.name)} />;
  return <div className="choice-list"><ListGroup title={t.chat.whichModel}>
    <ListRow testId="model-auto" label={t.chat.autoModel} detail={automatic?.description ?? t.chat.autoModelDetail} trailing={isAutomatic(value) ? <SelectedMark /> : undefined} onClick={() => pick(automatic?.value ?? "", "")} />
    {visible.map(row)}
  </ListGroup>{rest.length > 0 && <details className="disclosure"><summary>{t.chat.moreModels}</summary><ul className="list-group">{rest.map(row)}</ul></details>}</div>;
}

export function ThinkingChoices({ option, value, disabled, onPick }: { option: ConfigOption; value: string; disabled?: boolean; onPick: (value: string, name: string) => void }) {
  const { t } = useI18n();
  const automatic = option.options.find((choice) => isAutomatic(choice.value))?.value ?? "";
  const levels = [{ value: automatic, name: t.chat.defaultChoice }, ...option.options.filter((choice) => !isAutomatic(choice.value)).map((choice) => ({ value: choice.value, name: thinkingName(t, choice.value, choice.name) }))];
  return <fieldset className="choice-pills" disabled={disabled}>
    <legend className="section-title">{t.chat.thinking}</legend>
    <div className="choice-pills-row">{levels.map((level) => <label key={level.value || "automatic"} className="choice-pill"><input type="radio" name={option.id} checked={isAutomatic(value) ? isAutomatic(level.value) : level.value === value} onChange={() => onPick(level.value, level.name)} /><span>{level.name}</span></label>)}</div>
    <p className="meta">{t.chat.thinkingHint}</p>
  </fieldset>;
}
