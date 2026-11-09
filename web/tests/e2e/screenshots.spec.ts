import { mkdir } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import { zhTW as t } from "../../src/i18n/zh-TW";
import { newAgentMock, openSession, pushEvent, routeAgents } from "./agents-mock";
import { mockEngines, mockFiles, mockMetrics, readyEngine } from "./features";
import { mockHub } from "./mock";
import { mockTopology } from "./topology-mock";

test.use({ locale: "zh-TW" });
for (const viewport of [{ width: 390, height: 844 }, { width: 1280, height: 800 }]) {
  test(`all screens in zh-TW at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    test.setTimeout(120_000);
    await page.setViewportSize(viewport);
    await page.addInitScript(() => localStorage.setItem("language", "zh-TW"));
    const hub = await mockHub(page, "offline");
    await mockMetrics(page);
    const mock = newAgentMock(); await routeAgents(page, mock);
    const engines = await mockEngines(page, [readyEngine]);
    await mockFiles(page, ["report.md", "notes.txt"]);
    await page.route("**/api/v1/settings/uploads", (route) => route.fulfill({ json: { defaultLocation: { share: "Shared", folder: "" } } }));
    await page.route("**/api/v1/settings/history", (route) => route.fulfill({ json: { retentionDays: 90 } }));
    await page.route("**/api/v1/update", (route) => route.fulfill({ json: { hubVersion: "0.1.0", agentVersion: "0.1.0", latestVersion: "0.2.0", rollbackAvailable: true } }));
    await page.route("**/api/v1/ai-clients", (route) => route.fulfill({ json: [] }));
    await page.route("**/api/v1/audit*", (route) => route.fulfill({ json: { entries: [], nextCursor: null } }));
    await page.route("**/api/v1/setup", (route) => route.fulfill({ json: { step: "owner", completed: false } }));
    await page.route("**/api/v1/pairing/code", (route) => route.fulfill({ status: 201, json: { code: "482-731", expiresAt: new Date(Date.now() + 600_000).toISOString() } }));
    await page.route("**/api/v1/approvals", (route) => route.fulfill({ json: [{ id: "ap1", clientName: "Claude Code", operation: "command_run", target: "pc", params: { command: "git status" }, createdAt: new Date().toISOString(), expiresAt: new Date(Date.now() + 240_000).toISOString() }] }));
    const directory = `test-results/screens/${viewport.width}x${viewport.height}`;
    await mkdir(directory, { recursive: true });
    const capture = async (name: string) => {
      await expect(page.locator("html")).toHaveAttribute("lang", "zh-TW");
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: `${directory}/${name}.png`, animations: "disabled", fullPage: true });
    };
    await page.goto("/#/"); await expect(page.getByLabel(t.chat.message, { exact: true })).toBeVisible();
    await capture("new-task-off");
    hub.state = "online-ready"; await page.reload(); await expect(page.getByRole("status")).toContainText(t.state["online-ready"]);
    await capture("new-task-on");
    mock.agents = []; mock.models = []; engines.engines = [];
    await page.reload(); await expect(page.getByRole("link", { name: t.work.firstAssistant })).toBeVisible(); await capture("new-task-unconfigured");
    mock.agents = [{ id: "a1", name: "Claude Code", host: "pc", start: "claude acp" }]; engines.engines = [readyEngine];
    await page.reload();
    if (viewport.width < 1024) await page.getByTestId("open-drawer").click();
    await expect(page.getByRole("navigation", { name: t.product })).toBeVisible(); await capture("drawer-open");
    if (viewport.width < 1024) await page.keyboard.press("Escape");
    const id = openSession(mock);
    pushEvent(mock, id, "prompt", { text: "Review the project", attachments: [] });
    pushEvent(mock, id, "text", { content: { text: "## Review\n\nThe **build** is ready.\n\n```sh\nnpm run build\n```" } });
    pushEvent(mock, id, "tool", { sessionUpdate: "tool_call", toolCallId: "tool1", title: "Read package.json", status: "completed" });
    pushEvent(mock, id, "permission", { id: "permission1", toolCall: { toolCallId: "tool2", title: "Run build", rawInput: { command: "npm run build" } }, options: [{ optionId: "once", name: "Allow once", kind: "allow_once" }, { optionId: "deny", name: "Reject", kind: "reject_once" }] });
    await page.goto(`/#/work/${id}`);
    await expect(page.getByTestId("message-assistant")).toBeVisible();
    await expect(page.getByTestId("tool-line")).toBeVisible();
    await expect(page.getByTestId("prompt-card")).toBeVisible(); await capture("conversation-live");
    mock.work.push({ id: "ended1", kind: "assistant", agentId: "a1", agentName: "Claude Code", modelId: "", title: "Review the project", state: "ended", createdAt: "2026-11-03T09:00:00Z", updatedAt: "2026-11-03T09:01:00Z", endedAt: "2026-11-03T09:01:00Z" });
    mock.events.ended1 = mock.events[id].filter((e) => e.kind !== "permission");
    await page.goto("/#/work/ended1"); await expect(page.getByText(t.session.ended, { exact: true })).toBeVisible(); await capture("conversation-ended");
    await page.goto("/#/computer"); await expect(page.getByTestId("pc-state")).toBeVisible(); await capture("computer");
    await page.goto("/#/files"); await expect(page.getByTestId("file-destination")).toContainText("D:\\Shared"); await capture("send-empty");
    await page.getByRole("button", { name: t.files.text, exact: true }).click();
    await page.getByLabel(t.files.textToSend).fill("會議資料已整理完成，請確認。"); await capture("text-sheet"); await page.keyboard.press("Escape");
    await page.getByLabel(t.files.file, { exact: true }).setInputFiles([{ name: "report.md", mimeType: "text/plain", buffer: Buffer.from("report") }, { name: "failed.txt", mimeType: "text/plain", buffer: Buffer.from("notes") }]);
    await page.getByLabel(t.files.photo, { exact: true }).setInputFiles({ name: "photo.jpg", mimeType: "image/jpeg", buffer: Buffer.from("photo") });
    let release: () => void = () => undefined; let started = false;
    await page.route("**/api/v1/files/content?*", async (route) => {
      if (!started) await new Promise<void>((resolve) => { release = resolve; started = true; });
      await route.fulfill({ status: route.request().url().includes("failed.txt") ? 500 : 201 });
    });
    await page.getByTestId("send-button").click(); await expect.poll(() => started).toBe(true);
    await expect(page.getByTestId("send-item").first().getByRole("progressbar")).toBeVisible(); await capture("send-mixed-running");
    release(); await expect(page.getByTestId("upload-status")).toContainText("失敗 1 個"); await capture("send-finished-failure");
    await page.getByTestId("tab-receive").click(); await expect(page.getByRole("button", { name: "Shared", exact: true })).toBeVisible(); await capture("receive-root");
    await page.getByRole("button", { name: "Shared", exact: true }).click(); await expect(page.getByText("report.md", { exact: true })).toBeVisible(); await capture("receive-folder");
    await page.goto("/#/settings"); await expect(page.getByRole("link", { name: new RegExp(t.settings.sections.history) })).toContainText("90"); await capture("settings-index");
    for (const section of ["assistants", "models", "folders", "folders/uploads", "language", "computer", "updates", "history", "external-ai", "activity", "backup"]) {
      await page.goto(`/#/settings/${section}`); await expect(page.locator(".page")).toBeVisible();
      await capture(`settings-${section.replaceAll("/", "-")}`);
      if (section === "folders") {
        await page.getByRole("button", { name: t.shares.add, exact: true }).click();
        await expect(page.getByRole("button", { name: "D:\\", exact: true })).toBeVisible(); await capture("folder-browser-drives");
        await page.getByRole("button", { name: "D:\\", exact: true }).click();
        await expect(page.getByRole("button", { name: "Shared", exact: true })).toBeVisible(); await capture("folder-browser-folders");
        await page.getByRole("dialog").getByRole("button", { name: t.files.newFolder, exact: true }).click();
        await expect(page.getByRole("textbox", { name: t.files.newFolder, exact: true })).toBeVisible(); await capture("folder-browser-create");
        await page.keyboard.press("Escape");
      }
    }
    for (const section of ["assistants", "models"]) {
      await page.goto(`/#/settings/${section}/new`); await expect(page.getByLabel(t.agents.form.name, { exact: true })).toBeVisible();
      await expect(page.getByRole("button", { name: section === "assistants" ? "Hermes" : "LM Studio", exact: true })).toBeVisible();
      await capture(section === "assistants" ? "assistant-form" : "model-form");
    }
    hub.state = "unpaired";
    for (const step of ["owner", "pair", "wake", "assistant"] as const) {
      await page.evaluate((step) => { localStorage.setItem("setup:step", step); localStorage.removeItem("setup:done"); }, step);
      await page.goto("/#/welcome"); await page.reload();
      await expect(page.getByRole("heading", { name: t.wizard.titles[step], exact: true })).toBeVisible();
      if (step === "pair") { await page.getByRole("button", { name: t.action.pair }).click(); await expect(page.getByTestId("pairing-code")).toBeVisible(); }
      if (step === "assistant") await expect(page.getByRole("button", { name: "Hermes", exact: true })).toBeVisible();
      await capture(`first-run-${step}`);
    }
    hub.pendingApprovals = 1; hub.state = "online-ready";
    await page.goto("/#/approvals"); await page.reload(); await expect(page.getByTestId("prompt-card")).toBeVisible(); await capture("needs-approval");
  });
}

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`topology in en at ${viewport.width}x${viewport.height}`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await page.addInitScript(() => localStorage.setItem("language", "en"));
    await mockHub(page, "online-ready");
    await mockTopology(page);
    await page.goto("/#/topology");
    await expect(page.getByTestId("topology-frame-pi")).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await mkdir("test-results/screens", { recursive: true });
    await page.screenshot({ path: `test-results/screens/topology-${viewport.width}x${viewport.height}.png`, animations: "disabled", fullPage: true });
  });
}
