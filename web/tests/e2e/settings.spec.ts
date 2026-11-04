import { expect, test, type Page } from "@playwright/test";
import { newAgentMock, routeAgents } from "./agents-mock";
import { mockEngines, mockFiles, mockMetrics, readyEngine } from "./features";
import { mockHub } from "./mock";

async function setup(page: Page) {
  await mockHub(page, "online-ready"); await mockMetrics(page);
  const mock = newAgentMock(); await routeAgents(page, mock);
  await mockEngines(page, [readyEngine]); await mockFiles(page, []);
  const state = { retentionDays: 90, deleted: 0, updates: [] as string[], savedUploads: [] as unknown[] };
  await page.route("**/api/v1/settings/history", (route) => {
    if (route.request().method() === "PUT") state.retentionDays = route.request().postDataJSON().retentionDays;
    return route.fulfill({ json: { retentionDays: state.retentionDays } });
  });
  await page.route("**/api/v1/settings/uploads", (route) => {
    if (route.request().method() === "PUT") state.savedUploads.push(route.request().postDataJSON());
    return route.fulfill({ json: route.request().method() === "PUT" ? route.request().postDataJSON() : { defaultLocation: { share: "Shared", folder: "" } } });
  });
  await page.route("**/api/v1/work", (route) => {
    if (route.request().method() !== "DELETE") return route.fallback();
    state.deleted++; return route.fulfill({ status: 204 });
  });
  await page.route("**/api/v1/ai-clients", (route) => route.fulfill({ json: [] }));
  await page.route(/\/api\/v1\/update(?:\/rollback)?$/, (route) => {
    if (route.request().method() === "POST") {
      expect(route.request().postDataJSON()).toEqual({ confirmed: true });
      state.updates.push(new URL(route.request().url()).pathname); return route.fulfill({ status: 202 });
    }
    return route.fulfill({ json: { hubVersion: "v1", agentVersion: "v1", latestVersion: "v2", rollbackAvailable: true } });
  });
  return state;
}
test("index groups settings and displays current values", async ({ page }) => {
  await setup(page); await page.goto("/#/settings");
  await expect(page.locator(".page .list-group")).toHaveCount(3);
  await expect(page.getByRole("link", { name: /AI assistants/ })).toContainText("1");
  await expect(page.getByRole("link", { name: /Task history/ })).toContainText("90 days");
  await expect(page.getByRole("link", { name: /Updates/ })).toContainText("v2");
  await expect(page.getByRole("link", { name: /External AI access/ })).toContainText("Advanced");
});
test("direct form routes have closed Advanced and browser Back leaves the form", async ({ page }) => {
  await setup(page); await page.goto("/#/settings/assistants");
  await page.getByRole("button", { name: "Add AI assistant" }).click();
  await expect(page).toHaveURL(/settings\/assistants\/new$/);
  await expect(page.getByLabel("Command", { exact: true })).toBeHidden();
  await page.goBack();
  await expect(page.getByTestId("agent-row")).toBeVisible();
  await page.goto("/#/settings/models/e1");
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue("LM Studio");
  await expect(page.getByLabel("Start command")).toBeHidden();
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await expect(page).toHaveURL(/settings\/models$/);
});
test("retention saves and deleting ended history requires confirmation", async ({ page }) => {
  const state = await setup(page); await page.goto("/#/settings/history");
  await page.getByLabel("Keep task history").selectOption("0");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("status")).toHaveText("Saved."); expect(state.retentionDays).toBe(0);
  await page.getByRole("button", { name: "Delete all ended tasks" }).click();
  expect(state.deleted).toBe(0);
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click(); expect(state.deleted).toBe(0);
  await page.getByRole("button", { name: "Delete all ended tasks" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete all ended tasks" }).click();
  await expect.poll(() => state.deleted).toBe(1);
});

test("history pages open saved conversations and delete only ended ones after confirmation", async ({ page }) => {
  await setup(page);
  const mock = newAgentMock({ work: Array.from({ length: 31 }, (_, index) => ({
    id: `history-${index}`, kind: "assistant", agentId: "a1", agentName: "Claude Code", modelId: "",
    title: `Conversation ${index}`, state: index === 0 ? "ready" : "ended",
    createdAt: "2026-11-03T09:00:00Z", updatedAt: "2026-11-03T09:00:00Z",
    endedAt: index === 0 ? null : "2026-11-03T10:00:00Z",
  })) });
  mock.events["history-30"] = [{ seq: 1, kind: "prompt", data: { text: "Saved message" } }];
  await routeAgents(page, mock);
  await page.route("**/api/v1/settings/history", (route) => route.fulfill({ json: { retentionDays: 90 } }));
  let failDelete = true;
  await page.route("**/api/v1/work/history-1", (route) => failDelete
    ? route.fulfill({ status: 500, json: { error: { code: "failed", message: "Delete failed" } } })
    : route.fallback());
  await page.goto("/#/settings/history");
  const rows = page.getByTestId("history-row");
  await expect(rows).toHaveCount(30);
  await expect(rows.first().getByRole("button", { name: "Delete conversation" })).toHaveCount(0);
  await page.locator(".page").getByRole("button", { name: "Show more" }).click();
  await expect(rows).toHaveCount(31);
  await rows.last().getByRole("link").click();
  await expect(page.getByTestId("message-user")).toHaveText("Saved message");
  await page.goto("/#/settings/history");
  const remove = rows.filter({ has: page.getByRole("link", { name: "Conversation 1", exact: true }) }).getByRole("button", { name: "Delete conversation" });
  await remove.click();
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  expect(mock.work).toHaveLength(31);
  await remove.click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete conversation" }).click();
  await expect(page.getByRole("alert")).toHaveText("Delete failed");
  expect(mock.work).toHaveLength(31);
  failDelete = false;
  await remove.click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete conversation" }).click();
  await expect(rows.getByRole("link", { name: "Conversation 1", exact: true })).toHaveCount(0);
  expect(mock.work).toHaveLength(30);
});

test("history retries a failed load and shows the empty state", async ({ page }) => {
  await setup(page);
  let fail = true;
  await page.route(/\/api\/v1\/work\?/, (route) => fail
    ? route.fulfill({ status: 503 })
    : route.fulfill({ json: { items: [], nextBefore: null } }));
  await page.goto("/#/settings/history");
  await expect(page.getByRole("alert")).toBeVisible();
  fail = false;
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByText("No conversations yet.")).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
});
test("updates and rollback keep explicit confirmation", async ({ page }) => {
  const state = await setup(page); await page.goto("/#/settings/updates");
  for (const label of ["Apply update", "Roll back update"]) {
    await page.getByRole("button", { name: label, exact: true }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.getByRole("dialog").getByRole("button", { name: label, exact: true }).click();
    await expect(page.getByRole("status")).toContainText("Operation started");
  }
  expect(state.updates).toEqual(["/api/v1/update", "/api/v1/update/rollback"]);
});
test("upload locations keep folder selection and save", async ({ page }) => {
  const state = await setup(page); await page.goto("/#/settings/folders");
  await page.getByRole("link", { name: "Upload locations" }).click();
  await page.getByTestId("default-location").getByRole("button", { name: "Choose another" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Use this folder" }).click();
  await page.getByRole("checkbox").check(); await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("settings-saved")).toBeVisible();
  expect(state.savedUploads).toEqual([{ defaultLocation: { share: "Shared", folder: "" }, cameraDatedSubfolder: true }]);
});
test("ending a model keeps history and moves its idle row to Recent", async ({ page }) => {
  await setup(page);
  const mock = newAgentMock({ work: [{ id: "m1", kind: "model", agentId: "e1", agentName: "LM Studio", modelId: "qwen", title: "Model task", state: "ready", createdAt: "2026-11-03T09:00:00Z", updatedAt: "2026-11-03T09:00:00Z", endedAt: null }] });
  mock.events.m1 = [{ seq: 1, kind: "prompt", data: { text: "Keep this history" } }];
  await routeAgents(page, mock);
  await page.goto("/#/work/m1");
  await page.getByTestId("open-drawer").click();
  await expect(page.locator(".drawer-group-title")).toHaveText(["Recent"]);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Task actions" }).click();
  await page.getByRole("button", { name: "End task", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "End task", exact: true }).click();
  await expect(page.getByText("This task has ended.", { exact: true })).toBeVisible();
  await expect(page.getByTestId("message-user")).toHaveText("Keep this history");
  await expect(page.getByLabel("Message", { exact: true })).toHaveCount(0);
});

test("Escape dismisses sheets and restores focus", async ({ page }) => {
  await setup(page); await page.goto("/#/settings/folders/uploads");
  const trigger = page.getByTestId("default-location").getByRole("button", { name: "Choose another" });
  await trigger.click(); await expect(page.getByTestId("picker-path")).toHaveText("D:\\Shared");
  await page.keyboard.press("Escape"); await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(trigger).toBeFocused();
  await page.goto("/#/settings/history");
  const remove = page.getByRole("button", { name: "Delete all ended tasks" });
  await remove.click(); await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape"); await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(remove).toBeFocused();
});
