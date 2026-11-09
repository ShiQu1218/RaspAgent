import { expect, test, type Page } from "@playwright/test";
import { mockEngines, mockMetrics, readyEngine } from "./features";
import { claude, hermes, newAgentMock, routeAgents } from "./agents-mock";
import { mockHub } from "./mock";
import { samplePeers } from "./topology-mock";
import type { components } from "../../src/api/schema";

type Peer = components["schemas"]["Peer"];

async function setup(page: Page, peers: Peer[] | number, mock = newAgentMock()) {
  await mockHub(page, "online-ready");
  await mockMetrics(page); await mockEngines(page, [readyEngine]); await routeAgents(page, mock);
  await page.route("**/api/v1/peers", (route) => (typeof peers === "number" ? route.fulfill({ status: peers, json: { error: { code: "boom", message: "boom" } } }) : route.fulfill({ json: peers })));
}

/** desk is online with Codex; nas is off but still has a cached assistant. */
function peers(): Peer[] {
  const [desk, nas] = samplePeers();
  return [desk, { ...nas, topology: { ...desk.topology!, assistants: [{ ...desk.topology!.assistants[0], id: "n1", name: "Hermes NAS" }] } }];
}

test("other computers' assistants are listed after local ones and link to their node", async ({ page }) => {
  await setup(page, peers());
  await page.goto("/#/"); await page.locator(".composer-target").click();
  const sheet = page.getByRole("dialog");
  const desk = sheet.locator("section", { has: page.getByRole("heading", { name: "On desk", exact: true }) });
  await expect(desk.getByRole("link", { name: /Codex/ })).toHaveAttribute("href", "https://desk.tail1.ts.net:8443/#/?agent=c1");
});

test("an off computer's assistants are shown but not linked", async ({ page }) => {
  await setup(page, peers());
  await page.goto("/#/"); await page.locator(".composer-target").click();
  const nas = page.getByRole("dialog").locator("section", { has: page.getByRole("heading", { name: "On nas", exact: true }) });
  await expect(nas.getByTestId("peer-agent-choice")).toContainText("Hermes NAS");
  await expect(nas.getByTestId("peer-agent-choice")).toContainText("That computer is off.");
  await expect(nas.getByRole("link")).toHaveCount(0);
});

test("a failed peer list leaves the picker as it was", async ({ page }) => {
  await setup(page, 500);
  await page.goto("/#/"); await page.locator(".composer-target").click();
  const sheet = page.getByRole("dialog");
  await expect(sheet.getByRole("button", { name: "Done", exact: true })).toBeVisible();
  await expect(sheet.getByTestId("peer-agent-choice")).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("with no local assistant the peers' assistants replace the empty state", async ({ page }) => {
  await setup(page, peers(), newAgentMock({ agents: [], models: [] }));
  await mockEngines(page, []);
  await page.goto("/#/");
  await expect(page.getByRole("link", { name: /Codex/ })).toHaveAttribute("href", "https://desk.tail1.ts.net:8443/#/?agent=c1");
  await expect(page.getByText("Add an AI assistant, then tell it what to do from here.")).toHaveCount(0);
});

test("the agent link parameter preselects that local assistant", async ({ page }) => {
  await setup(page, [], newAgentMock({ agents: [claude, hermes] }));
  await page.goto("/#/?agent=a2");
  await expect(page.locator(".composer-target")).toContainText("Hermes");
});
