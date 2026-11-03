import { expect, test, type Page } from "@playwright/test";
import { newAgentMock, routeAgents } from "./agents-mock";
import { mockEngines } from "./features";
import { mockMetrics } from "./features";
import { mockHub, type MockHub, type PcState } from "./mock";

interface SetupMock {
  hub: MockHub;
  owners: unknown[];
  codes: number;
}

async function setup(page: Page, state: PcState = "unpaired"): Promise<SetupMock> {
  const hub = await mockHub(page, state);
  hub.setupComplete = false;
  await mockMetrics(page);
  await routeAgents(page, newAgentMock({ agents: [] }));
  await mockEngines(page);
  const mock: SetupMock = { hub, owners: [], codes: 0 };
  await page.route("**/api/v1/setup", (route) => {
    if (route.request().method() === "GET") {
      return route.fulfill({ json: { step: mock.owners.length ? "agent" : "owner", completed: false } });
    }
    mock.owners.push(route.request().postDataJSON());
    return route.fulfill({ json: { step: "agent", completed: false } });
  });
  await page.route("**/api/v1/pairing/code", (route) => {
    mock.codes += 1;
    const lifetime = mock.codes === 1 ? 2000 : 600_000;
    return route.fulfill({
      status: 201,
      json: { code: `CODE-${mock.codes}`, expiresAt: new Date(Date.now() + lifetime).toISOString() },
    });
  });
  await page.route("**/api/v1/ai-clients", (route) =>
    route.fulfill({
      status: 201,
      json: {
        id: "c1",
        name: "Hermes",
        createdAt: "2026-11-03T09:00:00Z",
        policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" },
        token: "wizard-token",
      },
    }),
  );
  return mock;
}


const claim = (page: Page) => page.getByRole("button", { name: "This is my account" }).click();
test("first visit has four steps and records the owner", async ({ page }) => {
  const mock = await setup(page);
  await page.goto("/");
  await expect(page.getByTestId("wizard-progress")).toContainText("1 of 4");
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "25");
  await claim(page);
  await expect(page.getByTestId("wizard-progress")).toContainText("2 of 4");
  await expect(page.getByRole("link", { name: "Download page" })).toBeVisible();
  await expect(page.getByTestId("hub-address")).toBeVisible();
  expect(mock.owners).toEqual([{ step: "owner", completed: false }]);
});
test("pairing code expires, renews, and pairing advances automatically", async ({ page }) => {
  const mock = await setup(page);
  await page.goto("/"); await claim(page);
  await page.getByRole("button", { name: "Get pairing code" }).click();
  await expect(page.getByTestId("pairing-code")).toHaveText("CODE-1");
  await expect(page.getByTestId("pairing-countdown")).toContainText("0:0");
  await expect(page.getByText("This code has expired")).toBeVisible({ timeout: 5000 });
  await page.getByRole("button", { name: "Get a new code" }).click();
  await expect(page.getByTestId("pairing-code")).toHaveText("CODE-2");
  mock.hub.state = "offline";
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByRole("heading", { name: "Test wake" })).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toContainText("3 of 4");
});
test("wake checklist stays hidden until requested or wake fails", async ({ page }) => {
  const mock = await setup(page, "offline");
  await page.goto("/"); await claim(page);
  await expect(page.getByText(/Wake-on-LAN is on in the BIOS/)).toBeHidden();
  await page.getByText("Things to check", { exact: true }).click();
  await expect(page.getByText(/Wake-on-LAN is on in the BIOS/)).toBeVisible();
  await page.getByText("Things to check", { exact: true }).click();
  await page.getByRole("button", { name: "Test it now" }).click();
  await expect.poll(() => mock.hub.posts.some((p) => p.includes("/power/wake"))).toBe(true);
  mock.hub.state = "wake-timeout";
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByRole("alert")).toContainText("BIOS");
  await expect(page.getByText(/Wake-on-LAN is on in the BIOS/)).toBeVisible();
});
test("wizard can be left and resumed at the same step", async ({ page }) => {
  await setup(page);
  await page.goto("/"); await claim(page);
  await page.getByRole("link", { name: "Leave for now" }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.reload();
  await page.getByTestId("open-drawer").click();
  await page.getByTestId("setup-resume").click();
  await expect(page.getByRole("heading", { name: "Connect your computer" })).toBeVisible();
});
test("last step offers assistant templates, is skippable and stays finished", async ({ page }) => {
  await setup(page, "online-ready");
  await page.goto("/"); await claim(page);
  await page.getByRole("button", { name: "Next" }).click();
  await expect(page.getByTestId("wizard-progress")).toContainText("4 of 4");
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "100");
  await expect(page.getByRole("button", { name: "Hermes" })).toBeVisible();
  await page.getByRole("button", { name: "Skip", exact: true }).click();
  await expect(page.getByRole("heading", { name: "What should your computer do today?" })).toBeVisible();
  await page.reload();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
  await page.getByTestId("open-drawer").click();
  await expect(page.getByTestId("setup-resume")).toHaveCount(0);
});
test("an already configured Raspberry Pi opens New task", async ({ page }) => {
  const mock = await setup(page, "online-ready"); mock.hub.setupComplete = true;
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "What should your computer do today?" })).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
});

test("last step saves an assistant from a template before finishing", async ({ page }) => {
  await setup(page, "online-ready"); await page.goto("/"); await claim(page);
  await page.getByRole("button", { name: "Next" }).click();
  await page.getByRole("button", { name: "Hermes", exact: true }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByLabel("Message", { exact: true })).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
});
test("saved progress from the old wizard resumes at the corresponding step", async ({ page }) => {
  await setup(page);
  await page.addInitScript(() => { if (!localStorage.getItem("setup:step")) localStorage.setItem("setup:step", "agent"); });
  await page.goto("/#/welcome");
  await expect(page.getByRole("heading", { name: "Connect your computer" })).toBeVisible();
  await page.evaluate(() => localStorage.setItem("setup:step", "engine"));
  await page.reload();
  await expect(page.getByTestId("wizard-progress")).toContainText("4 of 4");
  await expect(page.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "100");
});
