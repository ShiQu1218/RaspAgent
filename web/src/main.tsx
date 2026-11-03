import "@fontsource/public-sans/400.css";
import "@fontsource/public-sans/600.css";
import "@fontsource/jetbrains-mono/500.css";
import "@fontsource/jetbrains-mono/600.css";
import "./styles.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Shell } from "./app/Shell";
import { I18nProvider } from "./i18n";
import { Home } from "./screens/Home";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <I18nProvider>
      <Shell>
        <Home />
      </Shell>
    </I18nProvider>
  </StrictMode>,
);
