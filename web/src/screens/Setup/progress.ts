export const WIZARD_STEPS = ["owner", "pair", "wake", "assistant"] as const;
export type WizardStep = (typeof WIZARD_STEPS)[number];

const STEP_KEY = "setup:step";
const DONE_KEY = "setup:done";

export function wizardStep(): WizardStep | null {
  let saved = localStorage.getItem(STEP_KEY);
  if (saved === "agent") saved = "pair";
  if (["shares", "engine", "mcp"].includes(saved ?? "")) saved = "assistant";
  return WIZARD_STEPS.find((step) => step === saved) ?? null;
}

export function saveWizardStep(step: WizardStep) {
  localStorage.setItem(STEP_KEY, step);
}

export function finishWizard() {
  localStorage.setItem(DONE_KEY, "true");
  localStorage.removeItem(STEP_KEY);
}

export const wizardFinished = () => localStorage.getItem(DONE_KEY) === "true";
