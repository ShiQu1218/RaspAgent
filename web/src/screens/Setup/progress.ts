// A node has one setup step; progress saved by older multi-step wizards resumes there.
export type WizardStep = "assistant";

const STEP_KEY = "setup:step";
const DONE_KEY = "setup:done";

export function wizardStep(): WizardStep | null {
  return localStorage.getItem(STEP_KEY) ? "assistant" : null;
}

export function saveWizardStep(step: WizardStep) {
  localStorage.setItem(STEP_KEY, step);
}

export function finishWizard() {
  localStorage.setItem(DONE_KEY, "true");
  localStorage.removeItem(STEP_KEY);
}

export const wizardFinished = () => localStorage.getItem(DONE_KEY) === "true";
