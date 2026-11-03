import { expect, test, type Page } from "@playwright/test";
import { mockFiles, mockMetrics } from "./features";
import { mockHub } from "./mock";

const upload = async (page: Page) => {
  await page.getByRole("button", { name: "Add files" }).click();
  return page.getByLabel("Upload files", { exact: true }).setInputFiles({
    name: "new.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("abc"),
  });
};

test.beforeEach(async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page);
});

test("upload shows progress and handles 409 with an explicit overwrite confirmation", async ({ page }) => {
  const mock = await mockFiles(page, ["old.txt"]);
  mock.uploadStatus.push(409);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await upload(page);
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("new.txt");
  expect(mock.uploads).toHaveLength(1);
  await dialog.getByRole("button", { name: "Replace" }).click();
  await expect(page.getByTestId("upload-status")).toContainText("Uploaded");
  expect(mock.uploads[1]).toContain("overwrite=true");
  expect(mock.uploads[1]).toContain("confirmed=true");
});

test("failed upload offers retry and claims no success", async ({ page }) => {
  const mock = await mockFiles(page, []);
  mock.uploadStatus.push(500);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await upload(page);
  await expect(page.getByRole("alert")).toContainText("did not finish");
  await expect(page.getByTestId("upload-status")).toHaveCount(0);
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByTestId("upload-status")).toContainText("Uploaded");
});

test("Chinese and emoji filenames display correctly", async ({ page }) => {
  await mockFiles(page, ["報告 🎉 v2.txt"]);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await expect(page.getByTestId("file-row")).toContainText("報告 🎉 v2.txt");
  await expect(page.getByRole("link", { name: "報告 🎉 v2.txt" })).toHaveAttribute(
    "href",
    /path=%E5%A0%B1%E5%91%8A/,
  );
});

test("files explain why they are unavailable while PC is off", async ({ page }) => {
  await page.unrouteAll();
  await mockHub(page, "offline");
  await mockMetrics(page);
  await mockFiles(page, []);
  await page.goto("/#/files");
  await expect(page.getByText("Turn on your computer first")).toBeVisible();
  await expect(page.getByLabel("Upload files", { exact: true })).toHaveCount(0);
});

test("Files add sheet places clipboard after upload actions", async ({ page }) => {
  await mockFiles(page, []);
  await page.goto("/#/files/Shared");
  await page.getByRole("button", { name: "Add files" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: "Send clipboard" })).toBeEnabled();
  const labels = await dialog.getByRole("button").allTextContents();
  expect(labels.indexOf("Send clipboard")).toBeGreaterThan(labels.indexOf("Upload files"));
  expect(labels.indexOf("Send clipboard")).toBeGreaterThan(labels.indexOf("Take a photo"));
});

test("drawer reaches files and computer", async ({ page }) => {
  await mockFiles(page, []);
  await page.goto("/#/computer");
  await page.getByTestId("open-drawer").click();
  await page.getByRole("link", { name: "Files", exact: true }).click();
  await expect(page).toHaveURL(/#\/files/);
  await page.getByTestId("open-drawer").click();
  await page.getByRole("link", { name: "Computer", exact: true }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
});

test("delete requires confirmation and Escape returns focus", async ({ page }) => {
  await mockFiles(page, ["old.txt"]);
  const removed: string[] = [];
  await page.route("**/api/v1/files/content?*", async (route) => {
    if (route.request().method() === "DELETE") removed.push(route.request().url());
    await route.fulfill({ status: 204 });
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  const menu = page.getByRole("button", { name: "Actions for old.txt" });
  await menu.click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  expect(removed).toEqual([]);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(menu).toBeFocused();
  await menu.click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete", exact: true }).click();
  await expect.poll(() => removed.length).toBe(1);
  expect(removed[0]).toContain("confirmed=true");
});
