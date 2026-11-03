import { useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { ListGroup, ListRow } from "../../ui/primitives";
import { SettingsHeader } from "./SettingsHeader";

// Each language is named in itself so someone who cannot read the current one can still switch.
export const LANGUAGE_NAMES = { "zh-TW": "繁體中文", en: "English" } as const;

export function Language() {
  const { t, lang, toggle } = useI18n();
  return (
    <>
      <SettingsHeader title={t.settings.sections.language} />
      <div className="page">
        <ListGroup>
          {(["zh-TW", "en"] as const).map((option) => (
            <ListRow
              key={option}
              label={LANGUAGE_NAMES[option]}
              trailing={lang === option ? <Icon name="check" /> : undefined}
              onClick={lang === option ? undefined : toggle}
            />
          ))}
        </ListGroup>
      </div>
    </>
  );
}
