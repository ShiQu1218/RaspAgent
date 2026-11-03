import { expect, test, type Page } from "@playwright/test";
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
        name: "Claude Code",
        createdAt: "2026-11-03T09:00:00Z",
        policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" },
        token: "wizard-token",
      },
    }),
  );
  return mock;
}

const next = (page: Page) => page.getByRole("button", { name: "Next" }).click();

async function toStep(page: Page, title: string, steps: number) {
  await page.getByRole("button", { name: "This is my account" }).click();
  for (let index = 0; index < steps; index++) await next(page);
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

test("first visit starts the wizard and records the owner", async ({ page }) => {
  const mock = await setup(page);
  await page.goto("/");
  await expect(page.getByTestId("wizard-progress")).toContainText("1 of 7");
  await page.getByRole("button", { name: "This is my account" }).click();
  await expect(page.getByTestId("wizard-progress")).toContainText("2 of 7");
  expect(mock.owners).toEqual([{ step: "owner", completed: false }]);
});

test("pairing code displays a countdown and can be renewed", async ({ page }) => {
  await setup(page);
  await page.goto("/");
  await toStep(page, "Pair your PC", 1);
  await page.getByRole("button", { name: "Get pairing code" }).click();
  await expect(page.getByTestId("pairing-code")).toHaveText("CODE-1");
  await expect(page.getByTestId("pairing-countdown")).toContainText("0:0");
  await expect(page.getByText("This code has expired")).toBeVisible({ timeout: 5000 });
  await expect(page.getByTestId("pairing-code")).toHaveCount(0);
  await page.getByRole("button", { name: "Get a new code" }).click();
  await expect(page.getByTestId("pairing-code")).toHaveText("CODE-2");
});

test("wake test step reports failure with BIOS guidance", async ({ page }) => {
  const mock = await setup(page, "offline");
  await page.goto("/");
  await toStep(page, "Turn on your PC from here", 2);
  await page.getByRole("button", { name: "Test it now" }).click();
  await expect.poll(() => mock.hub.posts.some((post) => post.includes("/power/wake"))).toBe(true);
  mock.hub.state = "wake-timeout";
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByRole("alert")).toContainText("BIOS");
});

test("wizard can be left and resumed at the same step", async ({ page }) => {
  await setup(page);
  await page.goto("/");
  await toStep(page, "Pair your PC", 1);
  await page.getByRole("link", { name: "Leave for now" }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.reload();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.getByTestId("setup-resume").click();
  await expect(page.getByRole("heading", { name: "Pair your PC" })).toBeVisible();
});

test("MCP step gives a copyable Claude Code command", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await setup(page, "online-ready");
  await page.goto("/");
  await toStep(page, "Connect an AI", 5);
  await page.getByRole("button", { name: "Create token" }).click();
  await expect(page.getByTestId("new-token")).toContainText("claude mcp add");
  await page.getByRole("button", { name: "Copy command" }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain("wizard-token");
});

test("finished wizard does not appear again", async ({ page }) => {
  await setup(page, "online-ready");
  await page.goto("/");
  await toStep(page, "Connect an AI", 5);
  await page.getByRole("button", { name: "Skip" }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.reload();
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
  await expect(page.getByTestId("setup-resume")).toHaveCount(0);
});

test("a Hub that is already set up never opens the wizard", async ({ page }) => {
  const mock = await setup(page, "online-ready");
  mock.hub.setupComplete = true;
  await page.goto("/");
  await expect(page.getByTestId("pc-state")).toBeVisible();
  await expect(page.getByTestId("wizard-progress")).toHaveCount(0);
});
