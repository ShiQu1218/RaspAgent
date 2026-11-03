import "@fontsource/public-sans/400.css";
import "@fontsource/public-sans/600.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/jetbrains-mono/600.css";
import "./styles.css";
import "./ui/tokens.css";
import "./ui/ui.css";
import { StrictMode, useEffect, type ComponentType } from "react";
import { createRoot } from "react-dom/client";
import { LiveStatusProvider, useLiveStatus } from "./app/LiveStatus";
import { useRoute, type Route } from "./app/routes";
import { Shell, useDrawerButton } from "./app/Shell";
import { I18nProvider, useI18n } from "./i18n";
import { Activity } from "./screens/Activity";
import { Agents } from "./screens/Agents";
import { AIClients } from "./screens/AIClients";
import { Approvals } from "./screens/Approvals";
import { NewTask } from "./screens/work/NewTask";
import { Conversation } from "./screens/work/Conversation";
import { Engines } from "./screens/Engines";
import { FilesScreen } from "./screens/files/FilesScreen";
import { Computer } from "./screens/computer/Computer";
import { wizardFinished, wizardStep } from "./screens/Setup/progress";
import { Wizard } from "./screens/Setup/Wizard";
import { Shares } from "./screens/Shares";
import { ScreenHeader } from "./ui/primitives";

const SETTINGS: Record<string, ComponentType> = {
  assistants: Agents,
  models: Engines,
  folders: Shares,
  "external-ai": AIClients,
  activity: Activity,
};

function screenFor(route: Route): ComponentType {
  switch (route.name) {
    case "new":
      return NewTask;
    case "work":
      return Conversation;
    case "files":
      return FilesScreen;
    case "computer":
      return Computer;
    case "approvals":
      return Approvals;
    case "welcome":
      return Wizard;
    case "settings":
      return SETTINGS[route.params[0] ?? ""] ?? Agents;
  }
}

/** Gives a screen not yet rebuilt a way to open the drawer. */
function LegacyFrame({ Screen }: { Screen: ComponentType }) {
  const menuButton = useDrawerButton();
  const { t } = useI18n();
  return (
    <>
      <ScreenHeader menuButton={menuButton} title={t.product} />
      <Screen />
    </>
  );
}

function App() {
  const route = useRoute();
  useEffect(() => {
    if (/^#\/?chat\/?$/.test(location.hash)) location.replace("#/");
  }, [route]);
  const setupComplete = useLiveStatus().status?.setupComplete;
  // Only the first visit is sent here. Someone who left the wizard chose to, and gets a drawer link instead.
  useEffect(() => {
    if (setupComplete === false && !wizardStep() && !wizardFinished()) location.hash = "#/welcome";
  }, [setupComplete]);
  const Screen = screenFor(route);
  return <Shell route={route}>{["welcome", "files", "computer", "new", "work"].includes(route.name) ? <Screen /> : <LegacyFrame Screen={Screen} />}</Shell>;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <I18nProvider>
      <LiveStatusProvider>
        <App />
      </LiveStatusProvider>
    </I18nProvider>
  </StrictMode>,
);
