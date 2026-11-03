import { expect, test } from "@playwright/test";
import { mockMetrics } from "./features";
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
