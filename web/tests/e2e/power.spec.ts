import { expect, test } from "@playwright/test";
import { mockHub, type PcState } from "./mock";

const expectations: [PcState, string, string | null][] = [
  ["unpaired", "Power status unavailable", null],
  ["offline", "Computer is unreachable", "Wake"],
  ["waking", "Waiting for Windows", null],
  ["wake-timeout", "Windows response timed out", "Try again"],
  ["online-no-session", "Waiting for sign-in", "Shut down"],
  ["online-ready", "Computer is on", "Shut down"],
  ["shutting-down", "Shutting down", null],
  ["incompatible", "Update needed", null],
];

test("shows every PC state with a next action", async ({ page }) => {
  for (const [state, label, action] of expectations) {
    await page.unrouteAll();
    await mockHub(page, state);
    await page.goto("/#/computer");
    await expect(page.getByTestId("pc-state")).toHaveText(label);
    await expect(page.getByTestId("pc-next")).not.toBeEmpty();
    await expect(page.getByRole("button", { name: "Send clipboard" })).toHaveCount(0);
    if (action) await expect(page.getByRole("button", { name: action, exact: true })).toBeVisible();
    else await expect(page.getByTestId("primary-action")).toHaveCount(0);
  }
});

test("reload during waking resumes from server state", async ({ page }) => {
  await mockHub(page, "waking");
  await page.goto("/#/computer");
  await expect(page.getByTestId("pc-state")).toHaveText("Waiting for Windows");
  await page.reload();
  await expect(page.getByTestId("pc-state")).toHaveText("Waiting for Windows");
  await expect(page.getByTestId("elapsed")).toContainText("0:2");
});

test("shutdown requires explicit confirmation", async ({ page }) => {
  const hub = await mockHub(page, "online-ready");
  await page.goto("/#/computer");
  await page.getByRole("button", { name: "Shut down", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  expect(hub.posts).toEqual([]);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  expect(hub.posts).toEqual([]);
  await page.getByRole("button", { name: "Shut down", exact: true }).click();
  await dialog.getByRole("button", { name: "Shut down" }).click();
  await expect(page.getByTestId("pc-state")).toHaveText("Shutting down");
  expect(hub.posts).toEqual(['/api/v1/power/shutdown {"confirmed":true}']);
});

test("double tap on wake sends one request", async ({ page }) => {
  const hub = await mockHub(page, "offline");
  await page.goto("/#/computer");
  await page.getByRole("button", { name: "Wake", exact: true }).dblclick();
  await expect(page.getByTestId("pc-state")).toHaveText("Waiting for Windows");
  expect(hub.posts).toHaveLength(1);
});

test("unreachable Hub shows no stale PC state", async ({ page }) => {
  const hub = await mockHub(page, "online-ready");
  await page.goto("/#/computer");
  await expect(page.getByTestId("pc-state")).toHaveText("Computer is on");
  hub.down = true;
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect(page.getByTestId("pc-state")).toHaveText("Unknown");
  await expect(page.getByRole("alert")).toContainText("Cannot reach this computer");
  await expect(page.getByTestId("primary-action")).toHaveCount(0);
});

test("a node without power controls shows no pairing link", async ({ page }) => {
  await mockHub(page, "unpaired");
  await page.goto("/#/computer");
  await expect(page.getByTestId("pc-state")).toHaveText("Power status unavailable");
  await expect(page.getByRole("link", { name: "Connect your computer" })).toHaveCount(0);
  await expect(page.getByLabel("Computer", { exact: true })).toHaveCount(0);
});

test("power actions disappear without an error when the power API answers 404", async ({ page }) => {
  const hub = await mockHub(page, "online-ready");
  await page.route("**/api/v1/power/*", (route) => {
    hub.posts.push(new URL(route.request().url()).pathname);
    return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "Endpoint not found" } } });
  });
  await page.goto("/#/computer");
  await page.getByRole("button", { name: "Shut down", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Shut down" }).click();
  await expect.poll(() => hub.posts).toEqual(["/api/v1/power/shutdown"]);
  await expect(page.getByTestId("primary-action")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Computer actions" })).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByTestId("pc-state")).toHaveText("Computer is on");
});

test("incompatible state names the side to update", async ({ page }) => {
  const hub = await mockHub(page, "incompatible");
  hub.updateTarget = "agent";
  await page.goto("/#/computer");
  await expect(page.getByTestId("pc-next")).toContainText("computer");
});

test("restart is in overflow and requires confirmation", async ({ page }) => {
  const hub = await mockHub(page, "online-ready");
  await page.goto("/#/computer");
  await page.getByRole("button", { name: "Computer actions" }).click();
  await page.getByRole("button", { name: "Restart", exact: true }).click();
  expect(hub.posts).toEqual([]);
  await page.getByRole("dialog").getByRole("button", { name: "Restart", exact: true }).click();
  expect(hub.posts).toEqual(['/api/v1/power/reboot {"confirmed":true}']);
});
