import { expect, test } from "@playwright/test";
import { emptyHost, mockMetrics } from "./features";
import { mockHub } from "./mock";

test("metrics show not supported rather than zero", async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page);
  await page.goto("/#/computer");
  await expect(page.getByTestId("pc-metrics").getByTestId("metric-gpu")).toContainText("Not supported");
  await expect(page.getByTestId("pc-metrics").getByTestId("metric-cpu")).toContainText("12%");
  await expect(page.getByTestId("pc-metrics").getByTestId("metric-memory")).toContainText("8.0 / 32.0 GB");
});

test("stale metrics are visually marked", async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page, { stale: true });
  await page.goto("/#/computer");
  await expect(page.getByTestId("metrics-stale")).toBeVisible();
});

test("PC metrics are hidden while the PC is off", async ({ page }) => {
  await mockHub(page, "offline");
  await mockMetrics(page);
  await page.goto("/#/computer");
  await expect(page.getByTestId("pi-metrics")).toHaveCount(0);
  await expect(page.getByTestId("pc-metrics")).toHaveCount(0);
});

test("per-app usage is listed by CPU", async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page, {
    pc: {
      ...emptyHost,
      apps: [
        { name: "game.exe", processes: 1, cpuPercent: 37, memoryBytes: Math.round(1.5 * 1024 ** 3), gpuPercent: 12 },
        { name: "bg.exe", processes: 2, cpuPercent: 5, memoryBytes: 100 * 1024 ** 2, gpuPercent: null },
      ],
    },
  });
  await page.goto("/#/computer");
  const rows = page.getByTestId("pc-metrics").getByTestId("app-row");
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText("game.exe");
  await expect(rows.nth(0)).toContainText("37%");
  await expect(rows.nth(0)).toContainText("1.5 GB");
  await expect(rows.nth(0)).toContainText("GPU 12%");
  await expect(rows.nth(1)).not.toContainText("GPU");
});
