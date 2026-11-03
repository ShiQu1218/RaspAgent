import { defineConfig } from "@playwright/test";

const port = process.env.E2E_PORT ?? "5173";

export default defineConfig({
  testDir: "tests/e2e",
  reporter: "line",
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    viewport: { width: 390, height: 844 },
    locale: "en-US",
    // CI installs Playwright's Chromium; local machines use the installed Chrome.
    channel: process.env.CI ? undefined : "chrome",
  },
  webServer: {
    command: `npm run dev -- --host 127.0.0.1 --port ${port} --strictPort`,
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: !process.env.CI,
  },
});
