import "@fontsource/public-sans/400.css";
import "@fontsource/public-sans/600.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/jetbrains-mono/600.css";
import "./styles.css";
import { StrictMode, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { LiveStatusProvider, useLiveStatus } from "./app/LiveStatus";
import { Shell, useRoute } from "./app/Shell";
import { I18nProvider } from "./i18n";
import { Activity } from "./screens/Activity";
import { Agents } from "./screens/Agents";
import { AIClients } from "./screens/AIClients";
import { Approvals } from "./screens/Approvals";
import { ChatScreen } from "./screens/chat/ChatScreen";
import { Engines } from "./screens/Engines";
import { Files } from "./screens/Files";
import { Home } from "./screens/Home";
import { wizardFinished, wizardStep } from "./screens/Setup/progress";
import { Wizard } from "./screens/Setup/Wizard";
import { Shares } from "./screens/Shares";

const SCREENS = { home: Home, setup: Agents, agents: Agents, engines: Engines, shares: Shares, ai: AIClients, activity: Activity, approvals: Approvals, welcome: Wizard, chat: ChatScreen, files: Files };

function App() {
  const route = useRoute();
  const setupComplete = useLiveStatus().status?.setupComplete;
  // Only the first visit is sent here. Someone who left the wizard chose to, and gets a banner instead.
  useEffect(() => {
    if (setupComplete === false && !wizardStep() && !wizardFinished()) location.hash = "#/welcome";
  }, [setupComplete]);
  const Screen = SCREENS[route];
  return (
    <Shell route={route}>
      <Screen />
    </Shell>
  );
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
