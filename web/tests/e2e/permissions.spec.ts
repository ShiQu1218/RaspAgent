import { expect, test, type Page } from "@playwright/test";
import type { components } from "../../src/api/schema";
import { mockBrowse, mockMetrics } from "./features";
import { mockHub } from "./mock";

type Schemas = components["schemas"];

const longCommand = `powershell -NoProfile -Command "${"Get-ChildItem -Recurse D:\\very\\long\\path ".repeat(30)}END-OF-COMMAND"`;

const approval = (overrides: Partial<Schemas["Approval"]> = {}): Schemas["Approval"] => ({
  id: "ap1",
  clientName: "Claude on the Pi",
  operation: "command_run",
  target: "pc",
  params: { command: longCommand },
  createdAt: new Date().toISOString(),
  expiresAt: new Date(Date.now() + 240_000).toISOString(),
  ...overrides,
});

const client: Schemas["AiClient"] = {
  id: "c1",
  name: "Claude on the Pi",
  createdAt: "2026-11-03T09:00:00Z",
  policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" },
};

interface Mock {
  approvals: Schemas["Approval"][];
  decisions: { id: string; allow: boolean }[];
  clients: Schemas["AiClient"][];
  policies: Schemas["AiPolicy"][];
  shares: Schemas["Share"][];
  savedShares: Schemas["Share"][][];
  audit: Schemas["AuditEntry"][];
}

async function setup(page: Page, overrides: Partial<Mock> = {}) {
  const hub = await mockHub(page, "online-ready");
  await mockMetrics(page);
  await mockBrowse(page);
  const mock: Mock = {
    approvals: [],
    decisions: [],
    clients: [client],
    policies: [],
    shares: [{ name: "Shared", path: "D:\\Shared" }],
    savedShares: [],
    audit: [],
    ...overrides,
  };
  await page.route("**/api/v1/approvals", (route) => route.fulfill({ json: mock.approvals }));
  await page.route("**/api/v1/approvals/*/decision", (route) => {
    const id = new URL(route.request().url()).pathname.split("/").at(-2)!;
    mock.decisions.push({ id, allow: (route.request().postDataJSON() as { allow: boolean }).allow });
    mock.approvals = mock.approvals.filter((item) => item.id !== id);
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/v1/ai-clients", (route) => {
    if (route.request().method() === "GET") return route.fulfill({ json: mock.clients });
    const { name } = route.request().postDataJSON() as { name: string };
    const created = { ...client, id: "c2", name, token: "secret-token-value" };
    mock.clients.push(created);
    return route.fulfill({ status: 201, json: created });
  });
  await page.route("**/api/v1/ai-clients/*/policy", (route) => {
    const policy = route.request().postDataJSON() as Schemas["AiPolicy"];
    mock.policies.push(policy);
    return route.fulfill({ json: policy });
  });
  await page.route("**/api/v1/shares", (route) => {
    if (route.request().method() === "GET") return route.fulfill({ json: mock.shares });
    mock.shares = route.request().postDataJSON() as Schemas["Share"][];
    mock.savedShares.push(mock.shares);
    return route.fulfill({ json: mock.shares });
  });
  await page.route("**/api/v1/audit*", (route) => {
    const cursor = new URL(route.request().url()).searchParams.get("cursor");
    return route.fulfill({
      json: cursor ? { entries: mock.audit.slice(1) } : { entries: mock.audit.slice(0, 1), nextCursor: mock.audit.length > 1 ? "2" : null },
    });
  });
  return { hub, mock };
}

test("approval shows client, machine and full command without truncation", async ({ page }) => {
  await setup(page, { approvals: [approval()] });
  await page.goto("/#/approvals");
  const card = page.getByTestId("prompt-card");
  await expect(card).toContainText("Claude on the Pi");
  await expect(card).toContainText("on this computer");
  await card.getByText("Details", { exact: true }).click();
  await expect(card).toContainText("command_run");
  await expect(card).toContainText("END-OF-COMMAND");
});

test("long commands stay readable on a phone", async ({ page }) => {
  await setup(page, { approvals: [approval()] });
  await page.goto("/#/approvals");
  await page.getByTestId("prompt-card").getByText("Details", { exact: true }).click();
  await expect(page.getByTestId("prompt-parameters")).toContainText("END-OF-COMMAND");
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
  expect(overflow).toBe(false);
});

test("deny is as easy to reach as allow", async ({ page }) => {
  const { mock } = await setup(page, { approvals: [approval()] });
  await page.goto("/#/approvals");
  const allow = page.getByRole("button", { name: "Allow" });
  const deny = page.getByRole("button", { name: "Deny" });
  const [a, d] = [await allow.boundingBox(), await deny.boundingBox()];
  expect(d!.height).toBe(a!.height);
  expect(d!.width).toBe(a!.width);
  await deny.click();
  await expect(page.getByTestId("prompt-card")).toHaveCount(0);
  expect(mock.decisions).toEqual([{ id: "ap1", allow: false }]);
});

test("approval shows remaining time and expires visibly", async ({ page }) => {
  await setup(page, { approvals: [approval({ expiresAt: new Date(Date.now() + 2500).toISOString() })] });
  await page.goto("/#/approvals");
  await expect(page.getByTestId("approval-remaining")).toContainText("0:0");
  await expect(page.getByTestId("approval-remaining")).toContainText("Expired", { timeout: 6000 });
  await expect(page.getByRole("button", { name: "Allow" })).toHaveCount(0);
});

test("pending approval is visible from every screen", async ({ page }) => {
  const { hub } = await setup(page, { approvals: [approval()] });
  hub.pendingApprovals = 1;
  for (const route of ["/#/home", "/#/files", "/#/", "/#/settings"]) {
    await page.goto(route);
    await page.getByTestId("open-drawer").click();
    await expect(page.getByTestId("pending-approvals")).toContainText("1");
    await page.keyboard.press("Escape");
  }
  await page.getByTestId("open-drawer").click();
  await page.getByTestId("pending-approvals").click();
  await expect(page.getByTestId("prompt-card")).toBeVisible();
});

test("setting high-risk to allow shows the risk warning", async ({ page }) => {
  const { mock } = await setup(page);
  await page.goto("/#/ai");
  await expect(page.getByTestId("risk-warning")).toHaveCount(0);
  await page.getByLabel("Run commands, shut down, delete files").selectOption("allow");
  await expect(page.getByTestId("risk-warning")).toContainText("run programs");
  await page.getByRole("button", { name: "Save" }).click();
  await expect.poll(() => mock.policies).toEqual([{ read: "allow", control: "allow", "high-risk": "allow", "engine-config": "deny" }]);
});

test("permission-admin has no allow control", async ({ page }) => {
  await setup(page);
  await page.goto("/#/ai");
  const row = page.getByTestId("policy-permission-admin");
  await expect(row).toContainText("Never");
  await expect(row.locator("select")).toHaveCount(0);
});

test("token appears once with a copy action and an MCP setup snippet", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await setup(page);
  await page.goto("/#/ai");
  await page.getByLabel("New AI name").fill("Hermes");
  await page.getByRole("button", { name: "Create access key" }).click();
  const shown = page.getByTestId("new-token");
  await expect(shown).toContainText("secret-token-value");
  await expect(shown).toContainText("claude mcp add");
  await expect(shown).toContainText("/mcp");
  await shown.getByRole("button", { name: "Copy", exact: true }).click();
  await expect(shown.getByRole("button", { name: "Copied" })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain("secret-token-value");
  await page.reload();
  await expect(page.getByText("secret-token-value")).toHaveCount(0);
});

test("shared folders can be added and removed", async ({ page }) => {
  const { mock } = await setup(page);
  await page.goto("/#/shares");
  await page.getByText("Enter a path manually", { exact: true }).click();
  await page.getByLabel("Folder name").fill("Photos");
  await page.getByLabel("Folder path on the computer").fill("D:\\Photos");
  await page.locator("form").getByRole("button", { name: "Add folder" }).click();
  await expect(page.getByTestId("share-row")).toHaveCount(2);
  expect(mock.savedShares.at(-1)).toEqual([
    { name: "Shared", path: "D:\\Shared" },
    { name: "Photos", path: "D:\\Photos" },
  ]);
  await page.getByTestId("share-row").first().getByRole("button", { name: "Delete" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByTestId("share-row")).toHaveCount(1);
});

test("activity lists entries and loads older ones", async ({ page }) => {
  const entry = (id: string, operation: string): Schemas["AuditEntry"] => ({
    id,
    at: "2026-11-03T09:00:00Z",
    actorKind: "ai",
    actorId: "Hermes",
    operation,
    class: "high-risk",
    target: "pc",
    result: "denied",
  });
  await setup(page, { audit: [entry("1", "pc_shutdown"), entry("2", "command_run")] });
  await page.goto("/#/activity");
  const rows = page.getByTestId("activity-row");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText("pc_shutdown");
  await expect(rows.first()).toContainText("Hermes");
  await expect(rows.first()).toContainText("denied");
  await page.getByRole("button", { name: "Load older" }).click();
  await expect(rows).toHaveCount(2);
  await expect(page.getByRole("button", { name: "Load older" })).toHaveCount(0);
});

test("changing a folder location keeps its name", async ({ page }) => {
  const { mock } = await setup(page);
  await page.goto("/#/settings/folders");
  await page.getByTestId("share-row").getByRole("button", { name: "Change location" }).click();
  await expect(page.getByTestId("picker-path")).toHaveText("D:\\Shared");
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByTestId("share-row")).toContainText("D:\\Shared\\Reports");
  expect(mock.savedShares.at(-1)).toEqual([{ name: "Shared", path: "D:\\Shared\\Reports" }]);
});

test("adding a folder from the browser makes its name unique", async ({ page }) => {
  const { mock } = await setup(page);
  await page.goto("/#/settings/folders");
  await expect(page.getByLabel("Folder name")).toBeHidden();
  await page.getByRole("button", { name: "Add folder", exact: true }).click();
  await expect(page.getByTestId("picker-path")).toHaveText("This computer");
  await expect(page.getByRole("button", { name: "Use this folder" })).toBeDisabled();
  await page.getByRole("button", { name: "D:\\", exact: true }).click();
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByTestId("share-row")).toHaveCount(2);
  expect(mock.savedShares.at(-1)?.at(-1)).toEqual({ name: "Shared 2", path: "D:\\Shared" });
});

test("creating a folder in the browser opens it and shows plain errors", async ({ page }) => {
  const { mock } = await setup(page);
  const browser = await mockBrowse(page);
  await page.goto("/#/settings/folders");
  await page.getByRole("button", { name: "Add folder", exact: true }).click();
  await expect(page.getByRole("button", { name: "New folder", exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "D:\\", exact: true }).click();
  await page.getByRole("button", { name: "New folder", exact: true }).click();
  await page.getByLabel("New folder", { exact: true }).fill("CON");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("alert")).toHaveText("Windows does not allow that name.");
  await page.getByLabel("New folder", { exact: true }).fill("Photos");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("alert")).toHaveText("A folder with this name already exists.");
  await page.getByLabel("New folder", { exact: true }).fill("New photos");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByTestId("picker-path")).toHaveText("D:\\New photos");
  await expect(page.getByText("No folders here", { exact: true })).toBeVisible();
  expect(browser.created).toEqual(["D:\\New photos"]);
  await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByTestId("share-row")).toHaveCount(2);
  expect(mock.savedShares.at(-1)?.at(-1)).toEqual({ name: "New photos", path: "D:\\New photos" });
});

test("an older computer app explains how to enable folder browsing", async ({ page }) => {
  await setup(page);
  await page.route("**/api/v1/browse?*", (route) => route.fulfill({ status: 404, contentType: "text/plain", body: "404 page not found" }));
  await page.goto("/#/settings/folders");
  await page.getByRole("button", { name: "Add folder", exact: true }).click();
  await expect(page.getByRole("alert")).toHaveText("Update the app on your computer to browse folders.");
  await expect(page.getByRole("button", { name: "Use this folder" })).toBeDisabled();
});

test("folder browsing explains access denied", async ({ page }) => {
  await setup(page);
  await page.route("**/api/v1/browse?*", (route) => route.fulfill({ status: 403, json: { error: { code: "access_denied", message: "access_denied" } } }));
  await page.goto("/#/settings/folders");
  await page.getByRole("button", { name: "Change location" }).click();
  await expect(page.getByRole("alert")).toHaveText("You cannot open this folder.");
});

test("adding a folder waits for existing folder settings", async ({ page }) => {
  await setup(page);
  let release = () => {};
  const ready = new Promise<void>((resolve) => { release = resolve; });
  await page.route("**/api/v1/shares", async (route) => {
    await ready;
    return route.fulfill({ json: [{ name: "Shared", path: "D:\\Shared" }] });
  });
  await page.goto("/#/settings/folders");
  try { await expect(page.getByRole("button", { name: "Add folder", exact: true })).toBeDisabled(); }
  finally { release(); }
  await expect(page.getByRole("button", { name: "Add folder", exact: true })).toBeEnabled();
});
