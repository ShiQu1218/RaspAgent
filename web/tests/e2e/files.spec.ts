import { expect, test, type Page } from "@playwright/test";
import { mockFiles, mockMetrics } from "./features";
import { mockHub } from "./mock";

const upload = (page: Page) =>
  page.getByLabel("Upload a file").setInputFiles({
    name: "new.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("abc"),
  });

test.beforeEach(async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page);
});

test("upload shows progress and handles 409 with an explicit overwrite confirmation", async ({ page }) => {
  const mock = await mockFiles(page, ["old.txt"]);
  mock.uploadStatus.push(409);
  await page.goto("/#/files");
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
  await upload(page);
  await expect(page.getByRole("alert")).toContainText("did not finish");
  await expect(page.getByTestId("upload-status")).toHaveCount(0);
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByTestId("upload-status")).toContainText("Uploaded");
});

test("Chinese and emoji filenames display correctly", async ({ page }) => {
  await mockFiles(page, ["報告 🎉 v2.txt"]);
  await page.goto("/#/files");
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
  await expect(page.getByText("Turn on your PC first")).toBeVisible();
  await expect(page.getByLabel("Upload a file")).toHaveCount(0);
});

test("bottom navigation reaches every screen", async ({ page }) => {
  await mockFiles(page, []);
  await page.goto("/");
  await page.getByRole("link", { name: "Files" }).click();
  await expect(page).toHaveURL(/#\/files/);
  await page.getByRole("link", { name: "PC", exact: true }).click();
  await expect(page.getByTestId("pc-state")).toBeVisible();
});
