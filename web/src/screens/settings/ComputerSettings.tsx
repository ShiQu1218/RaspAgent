import { SettingsHeader } from "./SettingsHeader";
import { useLiveStatus } from "../../app/LiveStatus";
import { useI18n } from "../../i18n";
import { ListGroup, ListRow } from "../../ui/primitives";

export function ComputerSettings() {
  const { t } = useI18n();
  const { status } = useLiveStatus();
  return <><SettingsHeader title={t.settings.sections.computer} /><div className="page settings-page">
    <ListGroup><ListRow label={t.settings.version} value={<span className="mono">{status?.hubVersion}</span>} /></ListGroup>
  </div></>;
}
