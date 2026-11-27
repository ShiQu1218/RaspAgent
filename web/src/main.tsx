import "@fontsource/public-sans/400.css";
import "@fontsource/public-sans/600.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/jetbrains-mono/600.css";
import "./ui/tokens.css";
import "./ui/ui.css";
import { StrictMode, useEffect, type ComponentType } from "react";
import { createRoot } from "react-dom/client";
import { LiveStatusProvider, useLiveStatus } from "./app/LiveStatus";
import { useRoute, type Route } from "./app/routes";
import { Shell } from "./app/Shell";
import { I18nProvider } from "./i18n";
import { Activity } from "./screens/settings/Activity";
import { Agents } from "./screens/settings/Agents";
import { AIClients } from "./screens/settings/AIClients";
import { Approvals } from "./screens/Approvals";
import { NewTask } from "./screens/work/NewTask";
import { Conversation } from "./screens/work/Conversation";
import { Engines } from "./screens/settings/Engines";
import { TransferProvider } from "./screens/files/TransferContext";
import { FilesScreen } from "./screens/files/FilesScreen";
import { Computer } from "./screens/computer/Computer";
import { wizardFinished, wizardStep } from "./screens/Setup/progress";
import { Wizard } from "./screens/Setup/Wizard";
import { Shares } from "./screens/settings/Shares";
import { UploadSettings } from "./screens/settings/UploadSettings";
import { Backup } from "./screens/settings/Backup";
import { SettingsIndex } from "./screens/settings/SettingsIndex";
import { Language } from "./screens/settings/Language";
import { Capture } from "./screens/settings/Capture";
import { Hid } from "./screens/settings/Hid";
import { Notifications } from "./screens/settings/Notifications";
import { History } from "./screens/settings/History";
import { ComputerSettings } from "./screens/settings/ComputerSettings";
import { Updates } from "./screens/settings/Updates";
import "./screens/settings/settings.css";

const SETTINGS: Record<string, ComponentType> = {
  language: Language,
  history: History,
  capture: Capture,
  hid: Hid,
  notifications: Notifications,
  computer: ComputerSettings,
  updates: Updates,
  backup: Backup,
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
      return route.params[0] === "folders" && route.params[1] === "uploads" ? UploadSettings : SETTINGS[route.params[0] ?? ""] ?? SettingsIndex;
  }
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
  return <Shell route={route}><Screen /></Shell>;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <I18nProvider>
      <LiveStatusProvider>
        <TransferProvider><App /></TransferProvider>
      </LiveStatusProvider>
    </I18nProvider>
  </StrictMode>,
);
