import { expect, test } from "@playwright/test";
import { failedEngine, mockEngines, mockMetrics, readyEngine } from "./features";
import { mockHub } from "./mock";

test.beforeEach(async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page);
});

test("template pre-fills but stays editable and is unsaved until submitted", async ({ page }) => {
  const mock = await mockEngines(page);
  await page.goto("/#/engines");
  await page.getByRole("button", { name: "Add local model" }).click();
  await page.getByRole("button", { name: "LM Studio" }).click();
  await page.getByText("Advanced", { exact: true }).click();
  const start = page.getByLabel("Start command");
  await expect(start).toHaveValue("lms server start");
  expect(mock.saved).toEqual([]);
  await start.fill("D:\\Strata\\run-iq3_s.bat");
  await page.getByLabel("Name", { exact: true }).fill("Strata");
  await page.getByRole("button", { name: "Save" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Save" }).click();
  await expect(page.getByTestId("engine-row")).toContainText("Strata");
  expect(mock.saved[0]).toMatchObject({ name: "Strata", start: "D:\\Strata\\run-iq3_s.bat", confirmed: true });
});

test("failed engine shows error and recent output", async ({ page }) => {
  await mockEngines(page, [failedEngine]);
  await page.goto("/#/engines");
  await expect(page.getByTestId("engine-row")).toContainText("exited with code 1");
  await page.getByRole("button", { name: "Show output" }).click();
  await expect(page.getByTestId("engine-logs")).toContainText("port 1234 is already in use");
});

test("changing a command requires confirmation", async ({ page }) => {
  const mock = await mockEngines(page, [readyEngine]);
  await page.goto("/#/engines");
  await page.getByRole("button", { name: "Edit" }).click();
  await page.getByText("Advanced", { exact: true }).click();
  await page.getByLabel("Start command").fill("lms server start --port 1235");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  expect(mock.saved).toEqual([]);
  await page.getByRole("dialog").getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Add local model" })).toBeVisible();
  expect(mock.saved[0].confirmed).toBe(true);
});

test("renaming without a command change needs no confirmation", async ({ page }) => {
  const mock = await mockEngines(page, [readyEngine]);
  await page.goto("/#/engines");
  await page.getByRole("button", { name: "Edit" }).click();
  await page.getByLabel("Name", { exact: true }).fill("Local model");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Add local model" })).toBeVisible();
  expect(mock.saved[0]).toMatchObject({ name: "Local model", confirmed: false });
});

test("engine start is unavailable while the PC is off", async ({ page }) => {
  await page.unrouteAll();
  await mockHub(page, "offline");
  await mockMetrics(page);
  await mockEngines(page, [{ ...readyEngine, status: { state: "stopped" } }]);
  await page.goto("/#/engines");
  await expect(page.getByRole("button", { name: "Start" })).toBeDisabled();
  await expect(page.getByTestId("engine-row")).toContainText("Turn on your computer first");
});
