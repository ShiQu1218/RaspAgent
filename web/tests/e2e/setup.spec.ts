import { expect, test, type Page } from "@playwright/test";
import { newAgentMock, routeAgents } from "./agents-mock";
import { mockEngines } from "./features";
import { mockMetrics } from "./features";
import { mockHub, type MockHub, type PcState } from "./mock";

async function setup(page: Page, state: PcState = "unpaired"): Promise<MockHub> {
  const hub = await mockHub(page, state);
  hub.setupComplete = false;
  await mockMetrics(page);
  await routeAgents(page, newAgentMock({ agents: [] }));
  await mockEngines(page);
  return hub;
}

test("first visit has one step: add an AI assistant", async ({ page }) => {
  const calls: string[] = [];
  page.on("request", (request) => calls.push(new URL(request.url()).pathname));
  await setup(page);
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Hermes" })).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "This is my account" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Get pairing code" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Download page" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Test it now" })).toHaveCount(0);
  expect(calls.filter((path) => /\/api\/v1\/(setup|pairing|power)/.test(path))).toEqual([]);
});
test("wizard can be left and resumed", async ({ page }) => {
  await setup(page);
  await page.goto("/");
  await page.getByRole("link", { name: "Leave for now" }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.reload();
  await page.getByTestId("open-drawer").click();
  await page.getByTestId("setup-resume").click();
  await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toBeVisible();
});
test("skipping finishes setup and it stays finished", async ({ page }) => {
  await setup(page, "online-ready");
  await page.goto("/");
  await page.getByRole("button", { name: "Skip", exact: true }).click();
  await expect(page.getByRole("heading", { name: "What should your computer do today?" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toHaveCount(0);
  await page.getByTestId("open-drawer").click();
  await expect(page.getByTestId("setup-resume")).toHaveCount(0);
});
test("an already configured node opens New task", async ({ page }) => {
  const hub = await setup(page, "online-ready"); hub.setupComplete = true;
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "What should your computer do today?" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toHaveCount(0);
});
test("saving an assistant from a template finishes setup", async ({ page }) => {
  await setup(page, "online-ready"); await page.goto("/");
  await page.getByRole("button", { name: "Hermes", exact: true }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByLabel("Message", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toHaveCount(0);
});
test("saved progress from an older wizard resumes at the assistant step", async ({ page }) => {
  await setup(page);
  for (const step of ["owner", "pair", "wake", "agent", "engine"]) {
    await page.goto("/#/welcome"); await page.evaluate((saved) => localStorage.setItem("setup:step", saved), step); await page.reload();
    await expect(page.getByRole("heading", { name: "Add an AI assistant" })).toBeVisible();
  }
});
