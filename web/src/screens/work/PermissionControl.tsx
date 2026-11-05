import { useState } from "react";
import { useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { Button, ListGroup, ListRow } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { SelectedMark } from "./ModelChoices";
import type { ConfigOption } from "./sessionState";

const BYPASS = "bypassPermissions";
// From most to least careful, so the list reads as a scale.
const ORDER = ["plan", "default", "acceptEdits", "auto", BYPASS];
const rank = (value: string) => { const index = ORDER.indexOf(value); return index < 0 ? ORDER.length : index; };

/** Shows what the assistant may do unasked and changes it. The choices come from the assistant's own mode list. */
export function PermissionControl({ option, value, disabled, onPick }: { option: ConfigOption; value: string; disabled?: boolean; onPick: (value: string, name: string) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const modes: Record<string, { name: string; detail: string } | undefined> = t.permission.modes;
  const copy = (choice: ConfigOption["options"][number]) => modes[choice.value] ?? { name: choice.name, detail: choice.description ?? "" };
  const current = option.options.find((choice) => choice.value === value);
  const label = current ? copy(current).name : value;
  const bypass = value === BYPASS;
  const choices = [...option.options].sort((a, b) => rank(a.value) - rank(b.value));
  return <>
    <button type="button" className="composer-permission" data-tone={bypass ? "warn" : undefined} title={t.permission.change} aria-label={`${t.permission.change}: ${label}`} disabled={disabled} onClick={() => setOpen(true)}>
      <Icon name={bypass ? "shieldAlert" : "shield"} size={18} /><span>{label}</span>
    </button>
    {open && <Sheet title={t.permission.title} onClose={() => setOpen(false)}>
      <div className="choice-list"><ListGroup>{choices.map((choice) => {
        const text = copy(choice);
        return <ListRow key={choice.value} testId="permission-choice" label={text.name} detail={text.detail}
          leading={<span className="choice-icon" data-tone={choice.value === BYPASS ? "warn" : undefined}><Icon name={choice.value === BYPASS ? "shieldAlert" : "shield"} /></span>}
          trailing={choice.value === value ? <SelectedMark /> : undefined}
          onClick={() => { onPick(choice.value, text.name); setOpen(false); }} />;
      })}</ListGroup></div>
      <Button variant="ghost" block onClick={() => setOpen(false)}>{t.action.cancel}</Button>
    </Sheet>}
  </>;
}
