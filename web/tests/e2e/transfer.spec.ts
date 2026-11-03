import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import type { components } from "../../src/api/schema";
import { newAgentMock, openSession, routeAgents } from "./agents-mock";
import { mockBrowse, mockEngines, mockMetrics, readyEngine } from "./features";
import { mockHub, type PcState } from "./mock";

type Settings = components["schemas"]["UploadSettings"];

interface TransferMock {
  shares: string[];
  savedShares: components["schemas"]["Share"][][];
  /** Folder names by "share/path". */
  folders: Record<string, string[]>;
  settings: Settings;
  /** Paths of files that already exist. */
  existing: Set<string>;
  puts: { path: string; query: URLSearchParams }[];
  created: string[];
  extracts: URLSearchParams[];
  archiveConflicts: string[];
  downloads: string[];
  savedSettings: Settings[];
  clipboard: string;
  clipboardCode: string | null;
}

const failure = (status: number, code: string) => ({ status, json: { error: { code, message: code } } });

async function mockTransfer(page: Page, state: PcState = "online-ready", overrides: Partial<TransferMock> = {}) {
  await mockHub(page, state);
  await mockMetrics(page);
  await mockBrowse(page);
  const mock: TransferMock = {
    shares: ["Shared"],
    savedShares: [],
    folders: { "Shared/": ["Camera", "Inbox", "Reports"] },
    settings: {},
    existing: new Set(),
    puts: [],
    created: [],
    extracts: [],
    archiveConflicts: [],
    downloads: [],
    savedSettings: [],
    clipboard: "",
    clipboardCode: null,
    ...overrides,
  };
  let shares = mock.shares.map((name) => ({ name, path: `D:\\${name}` }));
  await page.route("**/api/v1/shares", (route) => {
    if (route.request().method() === "PUT") {
      shares = route.request().postDataJSON();
      mock.savedShares.push(shares);
      mock.shares = shares.map((share) => share.name);
    }
    return route.fulfill({ json: shares });
  });
  await page.route("**/api/v1/files?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    const key = `${query.get("share")}/${query.get("path") ?? ""}`;
    return route.fulfill({
      json: (mock.folders[key] ?? []).map((name) => ({
        name,
        isDir: true,
        sizeBytes: 0,
        modifiedAt: "2026-11-03T09:00:00Z",
      })),
    });
  });
  await page.route("**/api/v1/files/content?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    const path = query.get("path")!;
    mock.puts.push({ path, query });
    if (mock.existing.has(path) && query.get("overwrite") !== "true") {
      return route.fulfill(failure(409, "file_exists"));
    }
    mock.existing.add(path);
    return route.fulfill({
      status: 201,
      json: { name: path.split("/").pop(), isDir: false, sizeBytes: 3, modifiedAt: "2026-11-03T09:00:00Z" },
    });
  });
  await page.route("**/api/v1/files/folder?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    const path = query.get("path")!;
    const parts = path.split("/");
    const name = parts.pop()!;
    const key = `${query.get("share")}/${parts.join("/")}`;
    if (mock.folders[key]?.includes(name)) return route.fulfill(failure(409, "file_exists"));
    if (name === "CON") return route.fulfill(failure(400, "invalid_name"));
    mock.created.push(path);
    mock.folders[key] = [...(mock.folders[key] ?? []), name];
    return route.fulfill({
      status: 201,
      json: { name, isDir: true, sizeBytes: 0, modifiedAt: "2026-11-03T09:00:00Z" },
    });
  });
  await page.route("**/api/v1/files/archive*", (route) => {
    const url = new URL(route.request().url());
    if (route.request().method() === "GET") {
      mock.downloads.push(url.search);
      return route.fulfill({
        contentType: "application/zip",
        headers: { "Content-Disposition": 'attachment; filename="folder.zip"' },
        body: "zip",
      });
    }
    mock.extracts.push(url.searchParams);
    if (mock.archiveConflicts.length && url.searchParams.get("overwrite") !== "true") {
      return route.fulfill({
        status: 409,
        json: { error: { code: "file_exists", message: "conflict", conflicts: mock.archiveConflicts } },
      });
    }
    return route.fulfill({ status: 201 });
  });
  await page.route("**/api/v1/settings/uploads", (route) => {
    if (route.request().method() === "GET") return route.fulfill({ json: mock.settings });
    const input = route.request().postDataJSON() as Settings;
    mock.savedSettings.push(input);
    const locations = [input.defaultLocation, input.cameraLocation];
    if (locations.some((location) => location && !mock.shares.includes(location.share))) {
      return route.fulfill(failure(400, "invalid_upload_location"));
    }
    mock.settings = input;
    return route.fulfill({ json: input });
  });
  await page.route("**/api/v1/clipboard", (route) => {
    if (mock.clipboardCode) return route.fulfill(failure(503, mock.clipboardCode));
    if (route.request().method() === "GET") return route.fulfill({ json: { text: mock.clipboard } });
    mock.clipboard = (route.request().postDataJSON() as { text: string }).text;
    return route.fulfill({ status: 204 });
  });
  return mock;
}

/** 2026-11-03 14:25:30 in the Asia/Taipei timezone used by these tests. */
const CAPTURE_TIME = Date.UTC(2026, 10, 3, 6, 25, 30);

/** setInputFiles cannot set a capture time, so this assigns a File the way a phone camera produces it. */
const takePhoto = (input: Locator) =>
  input.evaluate((element: HTMLInputElement, lastModified) => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(["photo"], "image.JPG", { type: "image/jpeg", lastModified }));
    element.files = transfer.files;
    element.dispatchEvent(new Event("change", { bubbles: true }));
  }, CAPTURE_TIME);

const textFile = (name = "new.txt") => ({ name, mimeType: "text/plain", buffer: Buffer.from("abc") });
const zipFile = { name: "report.zip", mimeType: "application/zip", buffer: Buffer.from("zip") };

test.use({ timezoneId: "Asia/Taipei" });

test("camera uploads to the viewed folder", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", {
    settings: {
      defaultLocation: { share: "Shared", folder: "Inbox" },
      cameraLocation: { share: "Shared", folder: "Camera" },
    },
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Camera", exact: true }).click();
  await page.getByRole("button", { name: "Add files" }).click();
  const camera = page.getByLabel("Take a photo");
  await expect(camera).toHaveAttribute("accept", "image/*");
  await expect(camera).toHaveAttribute("capture", "environment");
  await takePhoto(camera);
  await expect(page.getByTestId("upload-status")).toContainText("Shared / Camera");
  expect(mock.puts.map((put) => put.path)).toEqual(["Camera/photo-20261103-142530.jpg"]);
});

test("camera photo name uses the capture time and a collision keeps both", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", {
    settings: { cameraLocation: { share: "Shared", folder: "Camera" } },
    existing: new Set(["Camera/photo-20261103-142530.jpg"]),
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Camera", exact: true }).click();
  await page.getByRole("button", { name: "Add files" }).click();
  await takePhoto(page.getByLabel("Take a photo"));
  await expect(page.getByTestId("upload-status")).toContainText("photo-20261103-142530-2.jpg");
  expect(mock.puts.map((put) => put.path)).toEqual([
    "Camera/photo-20261103-142530.jpg",
    "Camera/photo-20261103-142530-2.jpg",
  ]);
  expect(mock.puts.every((put) => !put.query.has("overwrite"))).toBe(true);
});




test("folder download link requests a zip", async ({ page }) => {
  const mock = await mockTransfer(page);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Folder actions" }).click();
  await expect(page.getByRole("button", { name: "Delete", exact: true })).toHaveCount(0);
  const link = page.getByRole("link", { name: "Download this folder as a zip" });
  await expect(link).toHaveAttribute("href", "/api/v1/files/archive?share=Shared&path=Reports");
  const download = page.waitForEvent("download");
  await link.click();
  await download;
});

test("folder selection falls back to zip when the browser has no folder picker", async ({ page }) => {
  await page.addInitScript(() => {
    delete (HTMLInputElement.prototype as unknown as Record<string, unknown>).webkitdirectory;
  });
  await mockTransfer(page);
  await page.goto("/#/files");
  await expect(page.getByLabel("Upload folder", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Add files" }).click();
  await expect(page.getByTestId("folder-fallback")).toContainText("zip");
});

test("folder upload creates its folders and keeps each file in place", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", {
    settings: { defaultLocation: { share: "Shared", folder: "Inbox" } },
    existing: new Set(["Inbox/album/taken.txt"]),
  });
  const album = join(mkdtempSync(join(tmpdir(), "transfer-")), "album");
  mkdirSync(join(album, "day 1"), { recursive: true });
  writeFileSync(join(album, "day 1", "a.txt"), "a");
  writeFileSync(join(album, "taken.txt"), "b");
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload folder", { exact: true }).setInputFiles(album);
  await expect(page.getByRole("alert")).toContainText("1 of 2 files");
  expect(mock.created).toEqual(["Inbox/album", "Inbox/album/day 1"]);
  expect(mock.puts.map((put) => put.path).sort()).toEqual(["Inbox/album/day 1/a.txt", "Inbox/album/taken.txt"]);
  expect(mock.puts.every((put) => !put.query.has("overwrite"))).toBe(true);
});

test("extract conflict asks before replacing", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", {
    settings: { defaultLocation: { share: "Shared", folder: "Inbox" } },
    archiveConflicts: ["notes.txt"],
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload files", { exact: true }).setInputFiles(zipFile);
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Shared / Inbox");
  await dialog.getByRole("button", { name: "Extract" }).click();

  await expect(dialog).toContainText("notes.txt");
  expect(mock.extracts).toHaveLength(1);
  expect(mock.extracts[0].get("path")).toBe("Inbox");
  expect(mock.extracts[0].has("overwrite")).toBe(false);

  await dialog.getByRole("button", { name: "Replace them" }).click();
  await expect(page.getByTestId("upload-status")).toContainText("Extracted report.zip");
  expect(mock.extracts[1].get("overwrite")).toBe("true");
  expect(mock.extracts[1].get("confirmed")).toBe("true");
  expect(mock.puts).toHaveLength(0);
});

test("a zip can be kept as a zip instead of extracted", async ({ page }) => {
  const mock = await mockTransfer(page);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload files", { exact: true }).setInputFiles(zipFile);
  await page.getByRole("button", { name: "Keep it as a zip" }).click();
  await expect(page.getByTestId("upload-status")).toContainText("report.zip");
  expect(mock.extracts).toHaveLength(0);
  expect(mock.puts.map((put) => put.path)).toEqual(["report.zip"]);
});

test("send text to PC clipboard and read it back", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const mock = await mockTransfer(page);
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByRole("button", { name: "Send clipboard" }).click();

  await page.getByLabel("Text to send").fill("會議連結 🎉");
  await page.getByRole("button", { name: "Send to computer" }).click();
  await expect(page.getByTestId("clipboard-sent")).toBeVisible();
  expect(mock.clipboard).toBe("會議連結 🎉");
  await expect(page.getByLabel("Text to send")).toHaveValue("");

  mock.clipboard = "from the PC";
  await page.getByRole("button", { name: "Read computer clipboard" }).click();
  await expect(page.getByLabel("Text from the computer")).toHaveValue("from the PC");
  await page.getByRole("button", { name: "Copy to this phone" }).click();
  await expect(page.getByRole("button", { name: "Copied" })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("from the PC");

  await page.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByRole("button", { name: "Send clipboard" }).click();
  await expect(page.getByLabel("Text from the computer")).toHaveCount(0);
});

test("clipboard explains when nobody is signed in", async ({ page }) => {
  const mock = await mockTransfer(page);
  mock.clipboardCode = "no_user_session";
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByRole("button", { name: "Send clipboard" }).click();
  await page.getByRole("button", { name: "Read computer clipboard" }).click();
  await expect(page.getByRole("alert")).toContainText("Nobody is signed in on your computer");

  await page.unrouteAll();
  await mockTransfer(page, "online-no-session");
  await page.goto("/#/files");
  await page.reload();
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByRole("button", { name: "Send clipboard" }).click();
  await expect(page.getByRole("alert")).toContainText("Nobody is signed in on your computer");
  await expect(page.getByRole("button", { name: "Read computer clipboard" })).toBeDisabled();
});


async function openChat(page: Page) {
  const mock = newAgentMock();
  await mockHub(page, "online-ready");
  await mockMetrics(page);
  await mockBrowse(page);
  await mockEngines(page, [readyEngine]);
  await routeAgents(page, mock);
  const uploads: string[] = [];
  const fail = { next: false };
  await page.route("**/api/v1/sessions/*/attachments?*", (route) => {
    const name = new URL(route.request().url()).searchParams.get("name")!;
    uploads.push(name);
    if (fail.next) {
      fail.next = false;
      return route.fulfill(failure(500, "failed"));
    }
    return route.fulfill({ status: 201, json: { name, path: `C:\\work\\${name}`, isImage: name.endsWith(".jpg") } });
  });
  const id = openSession(mock);
  await page.goto(`/#/work/${id}`);
  await expect(page.getByTestId("session-header")).toBeVisible();
  await page.getByRole("button", { name: "Add attachments" }).click();
  return { mock, uploads, fail };
}

test("chat attaches a file and a photo with removable previews", async ({ page }) => {
  const { mock, uploads } = await openChat(page);
  const camera = page.getByLabel("Take a photo");
  await expect(camera).toHaveAttribute("capture", "environment");
  await page.getByLabel("Attach a file").setInputFiles(textFile("notes.txt"));
  await takePhoto(camera);

  const items = page.getByTestId("attachment");
  await expect(items).toHaveCount(2);
  await expect(items.first()).toContainText("notes.txt");
  await expect(items.first().locator("img")).toHaveCount(0);
  await expect(items.last().locator("img")).toHaveAttribute("src", /^blob:/);
  await expect(items.last()).toContainText("photo-20261103-142530.jpg");
  expect(uploads).toEqual(["notes.txt", "photo-20261103-142530.jpg"]);

  await items.first().getByRole("button", { name: "Remove notes.txt" }).click();
  await expect(items).toHaveCount(1);

  await page.getByLabel("Message").fill("Look at this");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByTestId("message-user")).toContainText("photo-20261103-142530.jpg");
  await expect(items).toHaveCount(0);
  expect(mock.promptBodies).toEqual([
    {
      text: "Look at this",
      attachments: [{ name: "photo-20261103-142530.jpg", path: "C:\\work\\photo-20261103-142530.jpg", isImage: true }],
    },
  ]);
});

test("failed attachment does not send the message and can retry", async ({ page }) => {
  const { mock, uploads, fail } = await openChat(page);
  const send = page.getByRole("button", { name: "Send" });
  await page.getByLabel("Message").fill("Read this");
  await page.getByLabel("Attach a file").setInputFiles(textFile("good.txt"));
  await expect(send).toBeEnabled();

  fail.next = true;
  await page.getByLabel("Attach a file").setInputFiles(textFile("bad.txt"));
  await expect(page.getByRole("alert")).toContainText("bad.txt");
  await expect(send).toBeDisabled();
  expect(mock.prompts).toEqual([]);

  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(send).toBeEnabled();
  expect(uploads).toEqual(["good.txt", "bad.txt", "bad.txt"]);
});

test("removing a failed attachment unblocks sending", async ({ page }) => {
  const { fail } = await openChat(page);
  const send = page.getByRole("button", { name: "Send" });
  await page.getByLabel("Message").fill("Read this");
  fail.next = true;
  await page.getByLabel("Attach a file").setInputFiles(textFile("bad.txt"));
  await expect(send).toBeDisabled();
  await page.getByRole("button", { name: "Remove bad.txt" }).click();
  await expect(send).toBeEnabled();
});

test("uploads use the viewed folder instead of the default and Back restores root", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "Inbox" } } });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Add files" }).click();
  await expect(page.getByTestId("file-destination")).toContainText("Shared / Reports");
  await page.getByLabel("Upload files", { exact: true }).setInputFiles(textFile());
  await expect(page.getByTestId("upload-status")).toContainText("Shared / Reports");
  expect(mock.puts[0].path).toBe("Reports/new.txt");
  await page.goBack();
  await expect(page.getByRole("button", { name: "Reports", exact: true })).toBeVisible();
});

test("cancel aborts a transfer without reporting success", async ({ page }) => {
  await mockTransfer(page);
  let started = false;
  await page.route("**/api/v1/files/content?*", async (route) => {
    started = true;
    await new Promise((resolve) => setTimeout(resolve, 800));
    await route.fulfill({ status: 201 }).catch(() => undefined);
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload files", { exact: true }).setInputFiles(textFile());
  await expect.poll(() => started).toBe(true);
  await page.getByRole("region", { name: "Transfers" }).getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByTestId("upload-status")).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("multiple files upload in order to the default at root", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "Inbox" } } });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload files", { exact: true }).setInputFiles([textFile("one.txt"), textFile("two.txt")]);
  await expect(page.getByTestId("upload-status")).toContainText("two.txt");
  expect(mock.puts.map((put) => put.path)).toEqual(["Inbox/one.txt", "Inbox/two.txt"]);
});

test("removed default folder cannot silently redirect root uploads", async ({ page }) => {
  await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Removed", folder: "", invalid: true } } });
  await page.goto("/#/files");
  await expect(page.getByRole("status")).toContainText("was removed");
  await expect(page.getByRole("button", { name: "Add files" })).toBeEnabled();
  await page.getByRole("button", { name: "Add files" }).click();
  await expect(page.getByRole("button", { name: "Upload files", exact: true })).toBeDisabled();
  await expect(page.getByRole("button", { name: "Send clipboard" })).toBeEnabled();
  await page.keyboard.press("Escape");
});

test("finishing an upload refreshes the folder currently being viewed", async ({ page }) => {
  await mockTransfer(page, "online-ready", { folders: { "Shared/": ["Inbox", "Reports"], "Shared/Reports": ["Report child"], "Shared/Inbox": ["Inbox child"] } });
  let complete: () => void = () => undefined;
  let started = false;
  await page.route("**/api/v1/files/content?*", async (route) => {
    await new Promise<void>((resolve) => { complete = resolve; started = true; });
    await route.fulfill({ status: 201 });
  });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Add files" }).click();
  await page.getByLabel("Upload files", { exact: true }).setInputFiles(textFile());
  await expect.poll(() => started).toBe(true);
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await page.getByRole("button", { name: "Inbox", exact: true }).click();
  complete();
  await expect(page.getByTestId("upload-status")).toContainText("Shared / Reports");
  await expect(page.getByRole("button", { name: "Inbox child", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Report child", exact: true })).toHaveCount(0);
});

test("root uploads wait for destination settings, while a viewed folder remains usable", async ({ page }) => {
  await mockTransfer(page);
  await page.route("**/api/v1/settings/uploads", (route) => route.fulfill(failure(500, "unavailable")));
  await page.goto("/#/files");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(page.getByRole("button", { name: "Add files" })).toBeEnabled();
  await page.getByRole("button", { name: "Add files" }).click();
  await expect(page.getByRole("button", { name: "Upload files", exact: true })).toBeDisabled();
  await expect(page.getByRole("button", { name: "Send clipboard" })).toBeEnabled();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Shared", exact: true }).click();
  await expect(page.getByRole("button", { name: "Add files" })).toBeEnabled();
});

test("an upload location outside existing folders creates a folder entry and saves", async ({ page }) => {
  const mock = await mockTransfer(page);
  await page.goto("/#/settings/folders/uploads");
  await page.getByTestId("default-location").getByRole("button", { name: "Choose", exact: true }).click();
  await page.getByRole("button", { name: "D:\\", exact: true }).click();
  await page.getByRole("button", { name: "Outside", exact: true }).click();
  await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(mock.savedShares.at(-1)).toEqual([{ name: "Shared", path: "D:\\Shared" }, { name: "Outside", path: "D:\\Outside" }]);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("settings-saved")).toBeVisible();
  expect(mock.savedSettings.at(-1)?.defaultLocation).toEqual({ share: "Outside", folder: "" });
});

test("a nested upload location reuses the existing folder", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "Inbox" } } });
  await page.goto("/#/settings/folders/uploads");
  await page.getByTestId("default-location").getByRole("button", { name: "Choose another" }).click();
  await expect(page.getByTestId("picker-path")).toHaveText("D:\\Shared\\Inbox");
  await page.getByRole("button", { name: "Up one level" }).click();
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Use this folder" }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("settings-saved")).toBeVisible();
  expect(mock.savedShares).toHaveLength(0);
  expect(mock.savedSettings.at(-1)?.defaultLocation).toEqual({ share: "Shared", folder: "Reports" });
});

test("clipboard remains usable without an upload destination", async ({ page }) => {
  await mockTransfer(page, "online-ready", { shares: [] });
  await page.goto("/#/files");
  await page.getByRole("button", { name: "Add files" }).click();
  await expect(page.getByRole("button", { name: "Upload files", exact: true })).toBeDisabled();
  await expect(page.getByRole("button", { name: "Take a photo", exact: true })).toBeDisabled();
  await page.getByRole("button", { name: "Send clipboard" }).click();
  await expect(page.getByLabel("Text to send")).toBeVisible();
});

test("a drive-root upload location keeps its root path and relative folders", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { shares: ["D"], settings: { defaultLocation: { share: "D", folder: "" } } });
  await page.route("**/api/v1/shares", (route) => route.fulfill({ json: [{ name: "D", path: "D:\\" }] }));
  await page.goto("/#/settings/folders/uploads");
  await page.getByTestId("default-location").getByRole("button", { name: "Choose another" }).click();
  await expect(page.getByTestId("picker-path")).toHaveText("D:\\");
  await page.getByRole("button", { name: "Work", exact: true }).click();
  await page.getByRole("button", { name: "Reports", exact: true }).click();
  await page.getByRole("button", { name: "Use this folder" }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("settings-saved")).toBeVisible();
  expect(mock.savedShares).toHaveLength(0);
  expect(mock.savedSettings.at(-1)?.defaultLocation).toEqual({ share: "D", folder: "Work/Reports" });
});
