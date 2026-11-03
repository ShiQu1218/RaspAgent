import { useDrawerButton } from "../../app/Shell";
import { useI18n } from "../../i18n";
import { ListGroup, ListRow, ScreenHeader } from "../../ui/primitives";

export function Language() {
  const { t, lang, toggle } = useI18n();
  return <><ScreenHeader menuButton={useDrawerButton()} title={t.settings.sections.language} /><div className="page"><ListGroup><ListRow label={t.settings.sections.language} value={lang} onClick={toggle} /></ListGroup></div></>;
}
