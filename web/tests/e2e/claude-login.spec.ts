import { expect, test, type Page } from "@playwright/test";
import type { components } from "../../src/api/schema";
import { newAgentMock, routeAgents } from "./agents-mock";
import { mockHub } from "./mock";

type Input = components["schemas"]["ClaudeAuthInput"];
type Status = components["schemas"]["ClaudeAuthStatus"];
const officialURL = "https://claude.com/cai/oauth/authorize?response_type=code&state=test-state&code_challenge=challenge&code_challenge_method=S256";

async function setupLogin(page: Page) {
  await mockHub(page, "online-ready");
  await routeAgents(page, newAgentMock());
  const requests: Input[] = [];
  const mock = { state: "starting" as Status["state"], failPolls: 0, error: undefined as string | undefined };
  await page.route("**/api/v1/agents/claude-auth", async (route) => {
    const body = route.request().postDataJSON() as Input;
    requests.push(body);
    if (body.action === "status" && mock.failPolls-- > 0) return route.fulfill({ status: 503, json: { error: { code: "offline", message: "Host offline" } } });
    if (body.action === "start") { mock.state = "starting"; mock.error = undefined; }
    if (body.action === "code") mock.state = "verifying";
    if (body.action === "cancel") mock.state = "cancelled";
    return route.fulfill({ headers: { "Cache-Control": "no-store" }, json: { id: "login1", state: mock.state, expiresAt: new Date(Date.now() + 300_000).toISOString(), ...(mock.state === "awaiting-code" ? { url: officialURL } : {}), ...(mock.error ? { error: mock.error } : {}) } satisfies Status });
  });
  await page.goto("/#/settings/assistants/a1");
  await expect(page.getByRole("button", { name: "Sign in to Claude Code" })).toBeVisible();
  return { mock, requests, section: page.getByRole("region", { name: "Claude Code sign-in" }) };
}

for (const host of ["pc", "pi"] as const) {
  test(`phone sign-in uses the selected ${host} host and keeps codes out of storage`, async ({ page }) => {
    const { mock, requests, section } = await setupLogin(page);
    await page.getByLabel("Runs on").selectOption(host);
    await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
    await expect(section.getByRole("status")).toHaveText("Preparing sign-in…");
    mock.state = "installing";
    await expect(section.getByRole("status")).toHaveText("Installing Claude Code on the selected host…");
    await expect(section.getByRole("button", { name: "Cancel", exact: true })).toBeEnabled();
    mock.state = "awaiting-code";
    const link = section.getByRole("link", { name: "Open official sign-in page" });
    await expect(link).toHaveAttribute("href", officialURL);
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");
    await expect(link).toHaveAttribute("target", "_blank");
    const code = section.getByLabel("Sign-in code");
    await expect(code).toHaveAttribute("type", "password");
    await expect(code).toHaveAttribute("autocomplete", "off");
    await code.fill("private-code#test-state");
    await code.press("Enter");
    await expect(section.getByRole("status")).toHaveText("Completing sign-in…");
    await expect(code).toHaveCount(0);
    mock.state = "success";
    await expect(section.getByRole("status")).toHaveText("Signed in on this host.");
    expect(requests.find((request) => request.action === "code")).toEqual({ host, action: "code", id: "login1", code: "private-code#test-state" });
    expect(requests.every((request) => request.host === host)).toBe(true);
    expect(await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }))).not.toContain("private-code");
    await page.getByRole("button", { name: "Back", exact: true }).click();
    expect(requests.some((request) => request.action === "cancel")).toBe(false);
  });
}

test("changing hosts cancels the old login and uses a fresh flow", async ({ page }) => {
  const { mock, requests, section } = await setupLogin(page);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  mock.state = "awaiting-code";
  await expect(section.getByLabel("Sign-in code")).toBeVisible();
  await section.getByLabel("Sign-in code").fill("private-code#test-state");
  await page.getByLabel("Runs on").selectOption("pi");
  await expect.poll(() => requests.some((request) => request.host === "pc" && request.action === "cancel")).toBe(true);
  await expect(section.getByLabel("Sign-in code")).toHaveCount(0);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  await expect.poll(() => requests.some((request) => request.host === "pi" && request.action === "start")).toBe(true);
  await section.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(section.getByRole("status")).toHaveText("Sign-in cancelled.");
});

test("installation failures show the reason and allow retrying", async ({ page }) => {
  const { mock, section } = await setupLogin(page);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  mock.state = "failed";
  mock.error = "Claude Code installation failed (exit 43); check network access, free disk space and execution-account permissions";
  await expect(section.getByRole("alert")).toHaveText(mock.error);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  await expect(section.getByRole("alert")).toHaveCount(0);
  mock.state = "installing";
  await expect(section.getByRole("status")).toHaveText("Installing Claude Code on the selected host…");
  await section.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(section.getByRole("status")).toHaveText("Sign-in cancelled.");
});

test("polling recovers from disconnects and expired flows can restart", async ({ page }) => {
  const { mock, requests, section } = await setupLogin(page);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  mock.failPolls = 2;
  await expect(section.getByRole("alert")).toBeVisible();
  mock.state = "expired";
  await expect(section.getByRole("status")).toHaveText("Sign-in expired. Start again.", { timeout: 7000 });
  await expect(section.getByRole("alert")).toHaveCount(0);
  await section.getByRole("button", { name: "Sign in to Claude Code" }).click();
  await expect(section.getByRole("status")).toHaveText("Preparing sign-in…");
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await expect.poll(() => requests.some((request) => request.action === "cancel")).toBe(true);
});
