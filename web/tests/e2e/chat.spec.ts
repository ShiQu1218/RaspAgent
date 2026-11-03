import { expect, test } from "@playwright/test";
import { chatError, delta, done, mockChat, mockEngines, mockMetrics, readyEngine } from "./features";
import { newAgentMock, routeAgents } from "./agents-mock";
import { mockHub } from "./mock";

test.beforeEach(async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page);
  await mockEngines(page, [readyEngine]);
  await routeAgents(page, newAgentMock({ agents: [] }));
});

async function send(page: import("@playwright/test").Page, text: string) {
  await page.goto("/#/chat");
  await page.getByRole("button", { name: "LM Studio" }).click();
  await page.getByLabel("Message").fill(text);
  await page.getByRole("button", { name: "Send" }).click();
}

test("chat streams text", async ({ page }) => {
  await mockChat(page, [delta("Hel"), delta("lo"), done]);
  await send(page, "Hi");
  await expect(page.getByTestId("message-assistant")).toHaveText("Hello");
  await expect(page.getByTestId("message-user")).toHaveText("Hi");
});

test("chat history survives reload", async ({ page }) => {
  await mockChat(page, [delta("Saved"), done]);
  await send(page, "Hi");
  await expect(page.getByTestId("message-assistant")).toHaveText("Saved");
  await page.reload();
  await expect(page.getByTestId("message-assistant")).toHaveText("Saved");
});

test("chat shows engine failure", async ({ page }) => {
  await mockChat(page, [chatError("model is not loaded")]);
  await send(page, "Hi");
  await expect(page.getByRole("alert")).toContainText("model is not loaded");
});

test("chat explains when no engine is ready", async ({ page }) => {
  await page.unrouteAll();
  await mockHub(page, "online-ready");
  await mockMetrics(page);
  await mockEngines(page, [{ ...readyEngine, status: { state: "stopped" } }]);
  await routeAgents(page, newAgentMock({ agents: [] }));
  await page.goto("/#/chat");
  await expect(page.getByText("Start an engine first")).toBeVisible();
  await expect(page.getByRole("button", { name: "Send" })).toHaveCount(0);
});

test("page returning from background shows true state", async ({ page }) => {
  const hub = await mockHub(page, "online-ready");
  await mockMetrics(page);
  await page.goto("/");
  await expect(page.getByTestId("pc-state")).toHaveText("On");
  await page.unroute("**/api/v1/status/events");
  hub.state = "offline";
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByTestId("pc-state")).toHaveText("Off");
});
