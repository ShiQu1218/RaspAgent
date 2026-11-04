import { ComputerPicker } from "../../app/ComputerPicker";
import { SettingsHeader } from "./SettingsHeader";
import { useLiveStatus } from "../../app/LiveStatus";
import { useI18n } from "../../i18n";
import { ListGroup, ListRow } from "../../ui/primitives";
import { PairStep } from "../Setup/Wizard";

export function ComputerSettings() {
  const { t } = useI18n();
  const { status } = useLiveStatus();
  return <><SettingsHeader title={t.settings.sections.computer} /><div className="page settings-page">
    <ListGroup><ListRow label={t.pi} value={<span className="mono">{status?.hubVersion}</span>} /><ListRow label={t.pc} value={<span className="mono">{status?.pc.agentVersion}</span>} /></ListGroup>
    <ComputerPicker />
    <p>{t.computers.addHint}</p>
    <PairStep />
  </div></>;
}
