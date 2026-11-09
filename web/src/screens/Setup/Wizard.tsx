import { useEffect } from "react";
import { useI18n } from "../../i18n";
import { AgentForm } from "../settings/AgentForm";
import { useDrawerButton } from "../../app/Shell";
import { Button, ScreenHeader } from "../../ui/primitives";
import { finishWizard, saveWizardStep } from "./progress";

export function Wizard() {
  const { t } = useI18n();
  const w = t.wizard;
  const menuButton = useDrawerButton();

  // Recording the step lets the drawer offer to continue after leaving.
  useEffect(() => saveWizardStep("assistant"), []);

  const finish = () => {
    finishWizard();
    location.hash = "#/";
  };

  return (
    <><ScreenHeader menuButton={menuButton} /><div className="page settings-page">
      <h1 className="headline">{w.title}</h1>
      <AgentForm embedded agent={null} onDone={finish} />
      <Button onClick={finish}>{w.skip}</Button>
      <a className="btn btn-ghost" href="#/home">
        {w.leave}
      </a>
    </div></>
  );
}
