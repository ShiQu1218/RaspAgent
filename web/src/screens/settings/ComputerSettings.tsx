import { useLiveStatus } from "../../app/LiveStatus";
import { useDrawerButton } from "../../app/Shell";
import { useI18n } from "../../i18n";
import { ListGroup, ListRow, ScreenHeader } from "../../ui/primitives";
import { PairStep } from "../Setup/Wizard";

export function ComputerSettings() {
  const { t } = useI18n();
  const { status } = useLiveStatus();
  return <><ScreenHeader menuButton={useDrawerButton()} title={t.settings.sections.computer} /><div className="page settings-page">
    <ListGroup><ListRow label={t.pi} value={<span className="mono">{status?.hubVersion}</span>} /><ListRow label={t.pc} value={<span className="mono">{status?.pc.agentVersion}</span>} /></ListGroup>
    <PairStep />
  </div></>;
}
