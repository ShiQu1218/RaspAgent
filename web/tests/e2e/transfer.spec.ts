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
    settings: { defaultLocation: { share: "Shared", folder: "" } },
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


const send = (page: Page) => page.getByTestId("send-button").click();

test("selection waits for Send, removal updates the ordered queue, and reload clears it", async ({ page }) => {
  const mock = await mockTransfer(page);
  await page.goto("/#/files");
  await page.getByLabel("File", { exact: true }).setInputFiles([textFile("one.txt"), textFile("two.txt"), textFile("three.txt")]);
  await expect(page.getByTestId("send-item")).toHaveCount(3);
  expect(mock.puts).toEqual([]);
  await page.getByRole("button", { name: "Remove two.txt" }).click();
  await expect(page.getByTestId("send-button")).toHaveText("Send 2 items");
  await send(page);
  await expect(page.getByTestId("upload-status")).toHaveText("2 sent · 0 failed · 0 skipped");
  expect(mock.puts.map((put) => put.path)).toEqual(["one.txt", "three.txt"]);
  await page.reload();
  await expect(page.getByTestId("send-item")).toHaveCount(0);
});

test("photos use camera location, dated folder, and collision-safe capture names", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", {
    settings: { defaultLocation: { share: "Shared", folder: "Inbox" }, cameraLocation: { share: "Shared", folder: "Camera" }, cameraDatedSubfolder: true },
    existing: new Set(["Camera/2026-11-03/photo-20261103-142530.jpg"]),
  });
  await page.goto("/#/files");
  const input = page.getByLabel("Photo", { exact: true });
  await expect(input).toHaveAttribute("accept", "image/*,video/*");
  await expect(input).toHaveAttribute("multiple", "");
  await expect(input).not.toHaveAttribute("capture");
  await expect(page.getByLabel("File", { exact: true })).not.toHaveAttribute("capture");
  await takePhoto(input);
  expect(mock.puts).toHaveLength(0);
  await send(page);
  await expect(page.getByTestId("upload-status")).toContainText("1 sent");
  expect(mock.created).toEqual(["Camera/2026-11-03"]);
  expect(mock.puts.map((put) => put.path)).toEqual(["Camera/2026-11-03/photo-20261103-142530.jpg", "Camera/2026-11-03/photo-20261103-142530-2.jpg"]);
  expect(mock.puts.every((put) => put.query.get("share") === "Shared" && !put.query.has("overwrite"))).toBe(true);
});

test("photos without camera location use the destination", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "Inbox" } } });
  await page.goto("/#/files"); await takePhoto(page.getByLabel("Photo", { exact: true })); await send(page);
  await expect(page.getByTestId("upload-status")).toContainText("1 sent");
  expect(mock.puts[0].path).toBe("Inbox/photo-20261103-142530.jpg");
});

for (const iphone of [false, true]) test(`folder fallback without a picker (iPhone=${iphone})`, async ({ page }) => {
  await page.addInitScript((iphone) => {
    if (iphone) Object.defineProperty(navigator, "userAgent", { value: "iPhone" });
    else delete (HTMLInputElement.prototype as unknown as Record<string, unknown>).webkitdirectory;
  }, iphone);
  await mockTransfer(page); await page.goto("/#/files");
  await expect(page.getByRole("button", { name: "Folder", exact: true })).toHaveCount(0);
  await expect(page.getByTestId("folder-fallback")).toContainText("zip");
});

test("folder upload creates parents and preserves file paths, with a replace decision", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "Inbox" } }, existing: new Set(["Inbox/album/taken.txt"]) });
  const album = join(mkdtempSync(join(tmpdir(), "transfer-")), "album");
  mkdirSync(join(album, "day 1"), { recursive: true }); writeFileSync(join(album, "day 1", "a.txt"), "a"); writeFileSync(join(album, "taken.txt"), "b");
  await page.goto("/#/files"); await page.getByLabel("Folder", { exact: true }).setInputFiles(album);
  await expect(page.getByTestId("send-item")).toContainText("2 files"); await send(page);
  await page.getByRole("dialog").getByRole("button", { name: "Replace", exact: true }).click();
  await expect(page.getByTestId("upload-status")).toContainText("1 sent");
  expect(mock.created).toEqual(["Inbox/album", "Inbox/album/day 1"]);
  expect(mock.puts.map((put) => put.path).sort()).toEqual(["Inbox/album/day 1/a.txt", "Inbox/album/taken.txt", "Inbox/album/taken.txt"]);
});

test("folder preparation failures report failure and can retry", async ({ page }) => {
  const mock = await mockTransfer(page);
  const album = join(mkdtempSync(join(tmpdir(), "transfer-")), "album"); mkdirSync(album); writeFileSync(join(album, "a.txt"), "a");
  let fail = true;
  await page.route("**/api/v1/files/folder?*", (route) => route.fulfill({ status: fail ? 500 : 201 }));
  await page.goto("/#/files"); await page.getByLabel("Folder", { exact: true }).setInputFiles(album); await send(page);
  await expect(page.getByTestId("upload-status")).toContainText("1 failed"); expect(mock.puts).toHaveLength(0);
  fail = false; await page.getByRole("button", { name: "Retry failed", exact: true }).click();
  await expect(page.getByTestId("upload-status")).toContainText("1 sent");
});

test("zip choices happen in queue order and extraction conflicts ask before replacing", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { archiveConflicts: ["notes.txt"] });
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([textFile(), zipFile]);
  await expect(page.getByRole("dialog")).toHaveCount(0); await send(page);
  const dialog = page.getByRole("dialog"); await expect(dialog).toContainText("Extract it into Shared"); expect(mock.puts).toHaveLength(1);
  await dialog.getByRole("button", { name: "Extract", exact: true }).click();
  await expect(dialog).toContainText("notes.txt"); expect(mock.extracts).toHaveLength(1);
  await dialog.getByRole("button", { name: "Replace them" }).click(); await expect(page.getByTestId("upload-status")).toContainText("2 sent");
  expect(mock.extracts[0].has("overwrite")).toBe(false); expect(mock.extracts[1].get("overwrite")).toBe("true"); expect(mock.extracts[1].get("confirmed")).toBe("true");
});

test("a zip can be kept and declining decisions skips items while continuing", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { existing: new Set(["taken.txt"]) });
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([zipFile, textFile("taken.txt"), { ...zipFile, name: "skip.zip" }, textFile("last.txt")]); await send(page);
  await page.getByRole("button", { name: "Keep it as a zip" }).click();
  await expect(page.getByRole("dialog")).toContainText("Replace taken.txt"); await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toContainText("skip.zip"); await page.keyboard.press("Escape");
  await expect(page.getByTestId("upload-status")).toHaveText("2 sent · 0 failed · 2 skipped");
  expect(mock.puts.map((put) => put.path)).toEqual(["report.zip", "taken.txt", "last.txt"]); expect(mock.extracts).toHaveLength(0);
});

test("declining extraction conflicts continues the queue", async ({ page }) => {
  await mockTransfer(page, "online-ready", { archiveConflicts: ["taken.txt"] });
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([zipFile, textFile()]); await send(page);
  await page.getByRole("button", { name: "Extract", exact: true }).click(); await expect(page.getByRole("dialog")).toContainText("taken.txt"); await page.keyboard.press("Escape");
  await expect(page.getByTestId("upload-status")).toHaveText("1 sent · 0 failed · 1 skipped");
});

test("queue survives navigation to Computer and refreshes the receive folder", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { folders: { "Shared/": ["Inbox", "Reports"], "Shared/Inbox": ["Inbox child"] } });
  let complete: () => void = () => undefined; let started = false; let reads = 0;
  await page.route("**/api/v1/files?*", (route) => { reads++; return route.fallback(); });
  await page.route("**/api/v1/files/content?*", async (route) => { if (!started) await new Promise<void>((resolve) => { complete = resolve; started = true; }); await route.fallback(); });
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([textFile("one.txt"), textFile("two.txt")]); await send(page); await expect.poll(() => started).toBe(true);
  await page.getByTestId("open-drawer").click(); await page.getByTestId("nav-computer").click(); await expect(page.getByTestId("pc-state")).toBeVisible();
  await page.getByTestId("open-drawer").click(); await page.getByTestId("nav-files").click(); await expect(page.getByTestId("send-item")).toHaveCount(2); await expect(page.getByTestId("send-button")).toHaveText("Cancel");
  await page.getByTestId("tab-receive").click(); await page.getByRole("button", { name: "Shared", exact: true }).click(); await page.getByRole("button", { name: "Inbox", exact: true }).click();
  const before = reads; complete(); await expect.poll(() => mock.puts.length).toBe(2); await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(page.getByRole("button", { name: "Inbox child", exact: true })).toBeVisible(); await page.getByTestId("tab-send").click(); await expect(page.getByTestId("upload-status")).toContainText("2 sent");
});

test("removing an item while another sends prevents the removed file from uploading", async ({ page }) => {
  const mock = await mockTransfer(page); let started = false; let complete: () => void = () => undefined;
  await page.route("**/api/v1/files/content?*", async (route) => { if (!started) await new Promise<void>((resolve) => { complete = resolve; started = true; }); await route.fallback(); });
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([textFile("first.txt"), textFile("removed.txt"), textFile("last.txt")]); await send(page); await expect.poll(() => started).toBe(true);
  await page.getByRole("button", { name: "Remove removed.txt" }).click(); complete();
  await expect(page.getByTestId("upload-status")).toContainText("2 sent"); expect(mock.puts.map((put) => put.path)).toEqual(["first.txt", "last.txt"]);
});

test("failures do not stop later items and Retry failed retries only failed items", async ({ page }) => {
  const mock = await mockTransfer(page); let fail = true;
  await page.route("**/api/v1/files/content?*", (route) => fail && !route.request().url().includes("good.txt") ? route.fulfill({ status: 500 }) : route.fallback());
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([textFile("bad1.txt"), textFile("good.txt"), textFile("bad2.txt")]); await send(page);
  await expect(page.getByTestId("upload-status")).toHaveText("1 sent · 2 failed · 0 skipped"); expect(mock.puts.map((put) => put.path)).toEqual(["good.txt"]);
  fail = false; await page.getByRole("button", { name: "Retry failed", exact: true }).click(); await expect(page.getByTestId("upload-status")).toHaveText("3 sent · 0 failed · 0 skipped");
  expect(mock.puts.map((put) => put.path)).toEqual(["good.txt", "bad1.txt", "bad2.txt"]); await send(page); await expect(page.getByTestId("send-item")).toHaveCount(0);
});

test("Cancel aborts the request and remaining queue, and unload warns only while running", async ({ page }) => {
  const mock = await mockTransfer(page); let started = false; let complete: () => void = () => undefined;
  await page.route("**/api/v1/files/content?*", async (route) => { await new Promise<void>((resolve) => { complete = resolve; started = true; }); await route.fulfill({ status: 201 }); });
  const warned = () => page.evaluate(() => !window.dispatchEvent(new Event("beforeunload", { cancelable: true })));
  await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles([textFile(), textFile("later.txt")]); expect(await warned()).toBe(false); await send(page); await expect.poll(() => started).toBe(true); expect(await warned()).toBe(true);
  await send(page); await expect(page.getByTestId("upload-status")).toHaveText("0 sent · 0 failed · 2 skipped"); expect(await warned()).toBe(false); complete(); expect(mock.puts).toHaveLength(0);
});

test("destination changes outside existing folders save immediately and preserve camera settings", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: { defaultLocation: { share: "Shared", folder: "" }, cameraLocation: { share: "Shared", folder: "Camera" }, cameraDatedSubfolder: true } });
  await page.goto("/#/files"); await page.getByTestId("file-destination").click(); await expect(page.getByRole("dialog")).toContainText("external AI");
  await page.getByRole("button", { name: "Up one level" }).click(); await page.getByRole("button", { name: "Outside", exact: true }).click(); await page.getByRole("button", { name: "Use this folder" }).click();
  await expect(page.getByTestId("file-destination")).toContainText("D:\\Outside");
  expect(mock.savedShares.at(-1)).toEqual([{ name: "Shared", path: "D:\\Shared" }, { name: "Outside", path: "D:\\Outside" }]);
  expect(mock.savedSettings.at(-1)).toEqual({ defaultLocation: { share: "Outside", folder: "" }, cameraLocation: { share: "Shared", folder: "Camera" }, cameraDatedSubfolder: true });
});

for (const settings of [{}, { defaultLocation: { share: "Removed", folder: "", invalid: true } }]) test(`missing or removed destination disables sending (${JSON.stringify(settings)})`, async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings }); await page.goto("/#/files"); await page.getByLabel("File", { exact: true }).setInputFiles(textFile());
  await expect(page.getByTestId("file-destination")).toContainText("Choose where to save"); await expect(page.getByTestId("send-button")).toBeDisabled(); expect(mock.puts).toHaveLength(0);
  await page.getByRole("button", { name: "Text", exact: true }).click(); await expect(page.getByLabel("Text to send")).toBeVisible();
});

test("settings failure disables sending without blocking selection", async ({ page }) => {
  await mockTransfer(page); await page.route("**/api/v1/settings/uploads", (route) => route.fulfill(failure(500, "unavailable")));
  await page.goto("/#/files"); await expect(page.getByRole("alert")).toBeVisible(); await page.getByLabel("File", { exact: true }).setInputFiles(textFile()); await expect(page.getByTestId("send-button")).toBeDisabled();
});

test("text sends immediately, Paste works, and Receive reads and copies the computer clipboard", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]); const mock = await mockTransfer(page, "online-ready", { shares: [] });
  await page.goto("/#/files"); await page.evaluate(() => navigator.clipboard.writeText("會議連結 🎉")); await page.getByRole("button", { name: "Text", exact: true }).click(); await page.getByRole("button", { name: "Paste", exact: true }).click();
  await expect(page.getByLabel("Text to send")).toHaveValue("會議連結 🎉"); await page.getByRole("button", { name: "Send to computer clipboard" }).click(); await expect(page.getByTestId("clipboard-sent")).toBeVisible(); expect(mock.clipboard).toBe("會議連結 🎉"); await expect(page.getByLabel("Text to send")).toHaveValue("");
  await page.keyboard.press("Escape"); mock.clipboard = "from the PC"; await page.getByTestId("tab-receive").click(); await page.getByRole("button", { name: "Computer clipboard" }).click();
  await expect(page.getByLabel("Text from the computer")).toHaveValue("from the PC"); await page.getByRole("button", { name: "Copy", exact: true }).click(); await expect(page.getByRole("button", { name: "Copied" })).toBeVisible(); expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("from the PC");
  await page.keyboard.press("Escape"); await page.getByTestId("tab-send").click(); await page.getByRole("button", { name: "Text", exact: true }).click(); await expect(page.getByLabel("Text from the computer")).toHaveCount(0);
});

test("Paste failure gives a manual alternative", async ({ page }) => {
  await mockTransfer(page); await page.goto("/#/files"); await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: undefined })); await page.getByRole("button", { name: "Text", exact: true }).click(); await page.getByRole("button", { name: "Paste", exact: true }).click(); await expect(page.getByRole("alert")).toContainText("Touch and hold the text box");
});

for (const state of ["online-ready", "online-no-session"] as const) test(`clipboard handles nobody signed in (${state})`, async ({ page }) => {
  await mockTransfer(page, state, { clipboardCode: "no_user_session" }); await page.goto("/#/files/receive"); await page.getByRole("button", { name: "Computer clipboard" }).click(); await expect(page.getByRole("alert")).toContainText("Nobody is signed in");
  if (state === "online-no-session") await expect(page.getByRole("button", { name: "Copy", exact: true })).toBeDisabled();
});

test("receive folder zip download and encoded breadcrumbs preserve browser Back", async ({ page }) => {
  await mockTransfer(page, "online-ready", { folders: { "Shared/": ["報告 #1"], "Shared/報告 #1": ["子資料夾 %"] } });
  await page.goto("/#/files/receive"); await page.getByRole("button", { name: "Shared", exact: true }).click(); await page.getByRole("button", { name: "報告 #1", exact: true }).click(); await expect(page).toHaveURL(/%E5%A0%B1%E5%91%8A%20%231/);
  await page.getByRole("button", { name: "子資料夾 %", exact: true }).click(); await page.goBack(); await expect(page.getByRole("button", { name: "子資料夾 %", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Folder actions" }).click(); const link = page.getByRole("link", { name: "Download this folder as a zip" }); await expect(link).toHaveAttribute("href", /archive\?share=Shared&path=/); const download = page.waitForEvent("download"); await link.click(); await download;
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

test("an upload location outside existing folders creates a folder entry and saves", async ({ page }) => {
  const mock = await mockTransfer(page, "online-ready", { settings: {} });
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
