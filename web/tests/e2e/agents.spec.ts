import { readFile } from "node:fs/promises";
import { expect, test, type Page } from "@playwright/test";
import { mockEngines, mockMetrics, readyEngine } from "./features";
import { mockHub } from "./mock";
import { claude, hermes, newAgentMock, openSession, pushEvent, routeAgents, type AgentMock } from "./agents-mock";

async function setup(page: Page, mock: AgentMock, state: "online-ready" | "offline" = "online-ready") {
  const hub = await mockHub(page, state);
  await mockMetrics(page);
  const engines = await mockEngines(page, [readyEngine]);
  await routeAgents(page, mock);
  return { hub, engines };
}

async function openAgentSession(page: Page, mock: AgentMock) {
  await setup(page, mock);
  const id = openSession(mock);
  await page.goto(`/#/work/${id}`);
  await expect(page.getByTestId("session-header")).toBeVisible();
  return mock.sessions[0].id;
}

const writeRequest = {
  id: "7",
  sessionId: "acp",
  toolCall: {
    toolCallId: "t1",
    title: "Write note.txt",
    kind: "edit",
    rawInput: { file_path: "D:\\work\\note.txt", content: `${"long line ".repeat(60)}END-OF-CONTENT` },
  },
  options: [
    { optionId: "once", name: "Allow once", kind: "allow_once" },
    { optionId: "always", name: "Allow always", kind: "allow_always" },
    { optionId: "no", name: "Reject", kind: "reject_once" },
  ],
};

const modelOption = {
  id: "model",
  name: "Model",
  category: "model",
  currentValue: "sonnet",
  options: [
    { value: "sonnet", name: "Sonnet" },
    { value: "opus", name: "Opus" },
  ],
};

const thinkingOption = {
  id: "depth",
  name: "Thinking depth",
  category: "thought_level",
  currentValue: "low",
  options: [
    { value: "low", name: "Quick" },
    { value: "high", name: "Deep" },
  ],
};

test.describe("assistant's own models", () => {
  const offered = {
    id: "model", name: "Model", category: "model", currentValue: "opus",
    options: [
      { value: "default", name: "Default (recommended)" },
      { value: "opus", name: "Opus 5.5", description: "For complex work" },
      { value: "sonnet", name: "Sonnet 5.5", description: "Most efficient" },
    ],
  };
  const thinking = {
    id: "effort", name: "Effort", category: "thought_level", currentValue: "medium",
    options: [{ value: "default", name: "Default" }, { value: "low", name: "Low" }, { value: "high", name: "High" }],
  };
  const withModels = () => ({ ok: true, configOptions: [offered] }) as AgentMock["testResult"];
  const withThinking = () => ({ ok: true, configOptions: [offered, thinking] }) as AgentMock["testResult"];
  const openAssistant = async (page: Page) => {
    await page.locator(".composer-target").click();
  };

  test("the picker lists them and the choice applies before the first message", async ({ page }) => {
    const mock = newAgentMock({ testResult: withModels() });
    await setup(page, mock);
    let promptsAtConfig = -1;
    await page.route("**/api/v1/sessions/*/config", (route) => { promptsAtConfig = mock.prompts.length; return route.fallback(); });
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(2);
    await expect(page.getByTestId("assistant-model-choice").first()).toContainText("For complex work");
    await page.getByTestId("assistant-model-choice").filter({ hasText: "Sonnet 5.5" }).click();
    await expect(page.locator(".composer-target")).toContainText("Sonnet 5.5");
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toBeVisible();
    expect(mock.created[0]).toEqual({ agentId: claude.id });
    expect(mock.configs).toEqual([{ optionId: "model", value: "sonnet" }]);
    expect(promptsAtConfig).toBe(0);
    expect(mock.prompts).toEqual(["First task"]);
    expect(mock.tested[0]).not.toHaveProperty("id");
    expect(mock.tested[0]).not.toHaveProperty("localModelEnv");
    expect(mock.tested[0]).toHaveProperty("autoInstall", false);
  });

  test("the chosen thinking depth applies after the model, before the first message", async ({ page }) => {
    const mock = newAgentMock({ testResult: withThinking() });
    await setup(page, mock);
    let promptsAtConfig = -1;
    await page.route("**/api/v1/sessions/*/config", (route) => { promptsAtConfig = mock.prompts.length; return route.fallback(); });
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByRole("group", { name: "Thinking" }).locator(".choice-pill")).toHaveText(["Automatic", "Low", "High"]);
    await page.getByRole("group", { name: "Thinking" }).getByRole("radio", { name: "High" }).click();
    await page.getByTestId("assistant-model-choice").filter({ hasText: "Sonnet 5.5" }).click();
    await expect(page.locator(".composer-target")).toContainText("Sonnet 5.5 · High");
    await openAssistant(page);
    await expect(page.getByRole("group", { name: "Thinking" }).getByRole("radio", { name: "High" })).toBeChecked();
    await page.getByTestId("assistant-model-choice").filter({ hasText: "Sonnet 5.5" }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toBeVisible();
    expect(mock.configs).toEqual([{ optionId: "model", value: "sonnet" }, { optionId: "effort", value: "high" }]);
    expect(promptsAtConfig).toBe(0);
  });

  test("thinking depth also works with the assistant's own model", async ({ page }) => {
    const mock = newAgentMock({ testResult: withThinking() });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await page.getByRole("group", { name: "Thinking" }).getByRole("radio", { name: "Low" }).click();
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toBeVisible();
    expect(mock.configs).toEqual([{ optionId: "effort", value: "low" }]);
  });

  test("thinking depth is hidden when the assistant offers none", async ({ page }) => {
    const mock = newAgentMock({ testResult: withModels() });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(2);
    await expect(page.getByRole("group", { name: "Thinking" })).toHaveCount(0);
  });

  test("a task on a model without thinking keeps the remembered depths", async ({ page }) => {
    const mock = newAgentMock({ testResult: withThinking() });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByRole("group", { name: "Thinking" })).toBeVisible();
    mock.initialEvents = [{ kind: "config", data: [{ ...offered, options: [...offered.options, { value: "haiku", name: "Haiku 4.5" }] }] }];
    await page.getByTestId("model-auto").click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toBeVisible();
    await expect.poll(() => page.evaluate((id) => localStorage.getItem(`work:options:${id}`), claude.id)).toContain("haiku");
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByRole("group", { name: "Thinking" }).locator(".choice-pill")).toHaveText(["Automatic", "Low", "High"]);
    expect(mock.tested).toHaveLength(1);
  });

  test("the list is fetched once and remembered", async ({ page }) => {
    const mock = newAgentMock({ testResult: withModels() });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(2);
    await page.reload();
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(2);
    expect(mock.tested).toHaveLength(1);
  });

  test("a running task refreshes the remembered list", async ({ page }) => {
    const refreshed = { ...offered, options: [...offered.options, { value: "haiku", name: "Haiku 5.5" }] };
    const mock = newAgentMock({ testResult: withModels(), initialEvents: [{ kind: "config", data: [refreshed] }] });
    await openAgentSession(page, mock);
    await expect.poll(() => page.evaluate((id) => localStorage.getItem(`work:options:${id}`), claude.id)).toContain("haiku");
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(3);
    expect(mock.tested).toHaveLength(0);
  });

  test("a task on a local model does not replace the remembered list", async ({ page }) => {
    const local = { ...offered, options: [{ value: "qwen", name: "Local list" }] };
    const mock = newAgentMock({ testResult: withModels(), initialEvents: [{ kind: "config", data: [local] }] });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await page.getByText("Local models and other options").click();
    await page.getByRole("button", { name: /qwen-3\.8/ }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toContainText("qwen-3.8");
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice").filter({ hasText: "Local list" })).toHaveCount(0);
  });

  test("when the list cannot be fetched the assistant's default still works", async ({ page }) => {
    const mock = newAgentMock({ testResult: { ok: false, error: "engine host is unavailable" } });
    await setup(page, mock);
    await page.goto("/#/");
    await openAssistant(page);
    await expect(page.getByText("Couldn't get the model list")).toBeVisible();
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toBeVisible();
    expect(mock.configs).toEqual([]);
  });

  test("a rejected model stops the message, closes the task and fetches the list again", async ({ page }) => {
    const mock = newAgentMock({ testResult: withModels() });
    await setup(page, mock);
    await page.route("**/api/v1/sessions/*/config", (route) => route.fulfill({ status: 400, json: { error: { code: "invalid", message: "unknown config option or value" } } }));
    await page.goto("/#/");
    await openAssistant(page);
    await page.getByTestId("assistant-model-choice").filter({ hasText: "Sonnet 5.5" }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("alert")).toContainText("Couldn't apply Sonnet 5.5");
    expect(mock.prompts).toEqual([]);
    expect(mock.closed).toHaveLength(1);
    await openAssistant(page);
    await expect(page.getByTestId("assistant-model-choice")).toHaveCount(2);
    expect(mock.tested).toHaveLength(2);
  });
});

test.describe("chat flow", () => {
  test("choosing a local model shows loading then opens the session", async ({ page }) => {
    const mock = newAgentMock({ createDelayMs: 400 });
    await setup(page, mock);
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByRole("button", { name: /qwen-3\.8/ }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("status")).toContainText("Loading qwen-3.8");
    await expect(page.getByTestId("session-header")).toContainText("qwen-3.8");
    await expect(page.getByLabel("Message")).toBeVisible();
    expect(mock.created[0]).toEqual({ agentId: claude.id, localModel: { engineId: "e1", id: "qwen-3.8" } });
  });

  test("model failure shows the reason and engine output", async ({ page }) => {
    const mock = newAgentMock({
      createFailures: [{ status: 400, code: "session_failed", message: "The model does not fit in memory" }],
    });
    await setup(page, mock);
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByRole("button", { name: /qwen-3\.8/ }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("alert")).toContainText("The model does not fit in memory");
    await page.getByText("Details", { exact: true }).click();
    await expect(page.getByTestId("engine-logs")).toContainText("port 1234 is already in use");
    await expect(page.getByText("context length")).toBeVisible();
  });

  test("a typed model ID can be used", async ({ page }) => {
    const mock = newAgentMock();
    await setup(page, mock);
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByLabel("Model ID").fill("my/custom-model");
    await page.getByRole("button", { name: "Use this model" }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("session-header")).toContainText("my/custom-model");
    expect(mock.created[0].localModel).toEqual({ engineId: "e1", id: "my/custom-model" });
  });

  test("permission card shows full parameters and every option the agent offered", async ({ page }) => {
    const mock = newAgentMock({ initialEvents: [{ kind: "permission", data: writeRequest }] });
    await openAgentSession(page, mock);
    const card = page.getByTestId("prompt-card");
    await expect(card).toContainText("Write note.txt");
    await card.getByText("Details", { exact: true }).click();
    await expect(card).toContainText("END-OF-CONTENT");
    await expect(card).toHaveCSS("background-color", "rgb(255, 240, 244)");
    for (const name of ["Allow once", "Allow always", "Reject"]) {
      await expect(card.getByRole("button", { name })).toBeVisible();
    }
    await card.getByRole("button", { name: "Allow always" }).click();
    await expect(card).toHaveCount(0);
    expect(mock.answers).toEqual([{ requestId: "7", optionId: "always" }]);
  });

  test("question options appear as buttons", async ({ page }) => {
    const question = {
      id: "q1",
      sessionId: "acp",
      toolCall: { toolCallId: "t2", title: "Which file should I change?" },
      options: [
        { optionId: "a", name: "main.go" },
        { optionId: "b", name: "util.go" },
      ],
    };
    const mock = newAgentMock({ initialEvents: [{ kind: "permission", data: question }] });
    await openAgentSession(page, mock);
    const card = page.getByTestId("prompt-card");
    await expect(card).toContainText("Which file should I change?");
    await expect(card.getByTestId("prompt-parameters")).toHaveCount(0);
    await card.getByRole("button", { name: "util.go" }).click();
    await expect(card).toHaveCount(0);
    expect(mock.answers).toEqual([{ requestId: "q1", optionId: "b" }]);
  });

  test("card survives reload and a second tab's answer clears it", async ({ page, context }) => {
    const mock = newAgentMock({ initialEvents: [{ kind: "permission", data: writeRequest }] });
    await openAgentSession(page, mock);
    await expect(page.getByTestId("prompt-card")).toBeVisible();
    await page.reload();
    await expect(page.getByTestId("prompt-card")).toContainText("Write note.txt");

    const second = await context.newPage();
    await setup(second, mock);
    await second.goto(`/#/work/${mock.sessions[0].id}`);
    await second.getByTestId("prompt-card").getByRole("button", { name: "Reject" }).click();
    await expect(second.getByTestId("prompt-card")).toHaveCount(0);
    await expect(page.getByTestId("prompt-card")).toHaveCount(0);
    expect(mock.answers).toEqual([{ requestId: "7", optionId: "no" }]);
  });

  test("typing slash lists commands and filtering 233 commands stays responsive", async ({ page }) => {
    const availableCommands = Array.from({ length: 233 }, (_, index) => ({
      name: `command-${index}`,
      description: `Does thing ${index}`,
    }));
    const mock = newAgentMock({
      initialEvents: [{ kind: "commands", data: { sessionUpdate: "available_commands_update", availableCommands } }],
    });
    await openAgentSession(page, mock);
    const message = page.getByLabel("Message");
    await message.fill("/");
    const list = page.getByTestId("command-list");
    await expect(list).toBeVisible();
    const started = Date.now();
    await message.pressSequentially("command-232", { delay: 10 });
    await expect(list.getByRole("button")).toHaveCount(1);
    expect(Date.now() - started).toBeLessThan(1500);
    await list.getByRole("button", { name: /command-232/ }).click();
    await expect(message).toHaveValue("/command-232 ");
    await expect(list).toHaveCount(0);
  });

  test("tool activity shows as a compact line", async ({ page }) => {
    const mock = newAgentMock({
      initialEvents: [
        { kind: "tool", data: { sessionUpdate: "tool_call", toolCallId: "t1", title: "Read main.go", status: "in_progress" } },
        { kind: "tool", data: { sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed" } },
        { kind: "text", data: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "All read." } } },
      ],
    });
    await openAgentSession(page, mock);
    const line = page.getByTestId("tool-line");
    await expect(line).toHaveCount(1);
    await expect(line).toContainText("Read main.go");
    await expect(line.locator(".tool-step")).toHaveAttribute("data-state", "done");
    expect((await line.boundingBox())!.height).toBeLessThanOrEqual(44);
    await expect(page.getByTestId("message-assistant")).toHaveText("All read.");
  });

  test("agent crash shows the error and a new session action", async ({ page }) => {
    const mock = newAgentMock({
      initialEvents: [
        { kind: "failed", data: { error: "agent exited", stderr: "panic: out of memory" } },
        { kind: "exited", data: { exitCode: 2, stderr: "panic: out of memory" } },
      ],
    });
    await openAgentSession(page, mock);
    await expect(page.getByRole("alert")).toContainText("agent exited");
    await page.getByText("Details", { exact: true }).click();
    await expect(page.getByTestId("session-output")).toContainText("panic: out of memory");
    await expect(page.getByLabel("Message")).toHaveCount(0);
    await page.getByRole("button", { name: "Start a new task with the same assistant" }).click();
    await expect(page.getByLabel("Message")).toBeVisible();
    expect(mock.closed).toHaveLength(0);
  });

  test("Pi agent with PC off offers turning on the PC", async ({ page }) => {
    const mock = newAgentMock({
      agents: [hermes],
      createFailures: [{ status: 503, code: "pc_offline", message: "pc_offline: the PC must be online" }],
    });
    const { hub } = await setup(page, mock, "offline");
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByRole("button", { name: /qwen-3\.8/ }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();

    await expect.poll(() => hub.posts.some((post) => post.includes("/power/wake"))).toBe(true);
    await expect(page.getByRole("status")).toContainText("Waking your computer");
    hub.state = "online-ready";
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await expect(page.getByTestId("session-header")).toContainText("qwen-3.8");
    expect(mock.created).toHaveLength(2);
  });

  test("thinking menu shows the reported options and is hidden when none exist", async ({ page }) => {
    const mock = newAgentMock({
      initialEvents: [{ kind: "config", data: [modelOption, thinkingOption] }],
    });
    await openAgentSession(page, mock);
    await page.getByRole("button", { name: "Task actions" }).click();
    await page.getByRole("button", { name: "Model and thinking" }).click();
    const thinking = page.getByRole("group", { name: "Thinking" });
    await expect(thinking.locator(".choice-pill")).toHaveText(["Automatic", "Low", "High"]);
    await thinking.getByRole("radio", { name: "High" }).click();
    await expect.poll(() => mock.configs).toEqual([{ optionId: "depth", value: "high" }]);

    pushEvent(mock, mock.sessions[0].id, "config", {
      sessionUpdate: "config_option_update",
      configOptions: [modelOption],
    });
    await expect(page.getByRole("group", { name: "Thinking" })).toHaveCount(0);
    await expect(page.getByTestId("assistant-model-choice")).toHaveText(["Sonnet", "Opus"]);
  });

  test("an open task shows its model and changes it from the composer, even while working", async ({ page }) => {
    const mock = newAgentMock({ initialEvents: [{ kind: "config", data: [modelOption, thinkingOption] }] });
    await openAgentSession(page, mock);
    const target = page.locator(".composer-target");
    await expect(target).toContainText("Sonnet · Low");
    await page.getByLabel("Message").fill("Work on this");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
    await expect(target).toBeEnabled();
    await target.click();
    await page.getByTestId("assistant-model-choice").filter({ hasText: "Opus" }).click();
    await expect.poll(() => mock.configs).toEqual([{ optionId: "model", value: "opus" }]);
    await expect(target).toContainText("Opus · Low");
  });

  test.describe("permission control", () => {
    const mode = {
      id: "mode", name: "Mode", category: "mode", currentValue: "default",
      options: [{ value: "default", name: "Manual" }, { value: "acceptEdits", name: "Accept edits" }, { value: "bypassPermissions", name: "Bypass permissions" }],
    };
    const offeredModel = { id: "model", name: "Model", category: "model", currentValue: "sonnet", options: [{ value: "sonnet", name: "Sonnet 5.5" }] };

    test("full access chosen before starting applies after the model and stays loud", async ({ page }) => {
      const mock = newAgentMock({ testResult: { ok: true, configOptions: [offeredModel, mode] } as AgentMock["testResult"] });
      await setup(page, mock);
      await page.goto("/#/");
      const chip = page.getByRole("button", { name: /Change permissions/ });
      await expect(chip).toContainText("Ask me every time");
      await chip.click();
      await page.getByTestId("permission-choice").filter({ hasText: "Full access" }).click();
      await expect(chip).toContainText("Full access");
      await expect(chip).toHaveAttribute("data-tone", "warn");
      await page.locator(".composer-target").click();
      await page.getByTestId("assistant-model-choice").filter({ hasText: "Sonnet 5.5" }).click();
      await expect(chip).toContainText("Full access");
      await page.getByLabel("Message").fill("First task");
      await page.getByRole("button", { name: "Send" }).click();
      await expect(page.getByTestId("session-header")).toBeVisible();
      expect(mock.configs).toEqual([{ optionId: "model", value: "sonnet" }, { optionId: "mode", value: "bypassPermissions" }]);
    });

    test("an open task changes its mode from the composer", async ({ page }) => {
      const mock = newAgentMock({ initialEvents: [{ kind: "config", data: [mode] }] });
      await openAgentSession(page, mock);
      const chip = page.getByRole("button", { name: /Change permissions/ });
      await chip.click();
      await page.getByTestId("permission-choice").filter({ hasText: "Can edit files" }).click();
      await expect.poll(() => mock.configs).toEqual([{ optionId: "mode", value: "acceptEdits" }]);
      await expect(chip).toContainText("Can edit files");
    });

    test("a saved full access is never sent when the assistant no longer offers it", async ({ page }) => {
      const mock = newAgentMock({ testResult: { ok: true, configOptions: [{ ...mode, options: mode.options.slice(0, 2) }] } as AgentMock["testResult"] });
      await setup(page, mock);
      await page.addInitScript((id) => localStorage.setItem("work:target", JSON.stringify({ kind: "assistant", id, assistantPermission: { optionId: "mode", value: "bypassPermissions", name: "Full access" } })), claude.id);
      await page.goto("/#/");
      await expect(page.getByRole("button", { name: /Change permissions/ })).toContainText("Ask me every time");
      await page.getByLabel("Message").fill("First task");
      await page.getByRole("button", { name: "Send" }).click();
      await expect(page.getByTestId("session-header")).toBeVisible();
      expect(mock.configs).toEqual([{ optionId: "mode", value: "default" }]);
    });

    test("an assistant without modes shows no control", async ({ page }) => {
      await setup(page, newAgentMock());
      await page.goto("/#/");
      await expect(page.locator(".composer-target")).toBeVisible();
      await expect(page.getByRole("button", { name: /Change permissions/ })).toHaveCount(0);
    });
  });

  test("an open task with nothing to change has no picker affordance", async ({ page }) => {
    const mock = newAgentMock();
    await openAgentSession(page, mock);
    const target = page.locator(".composer-target");
    await expect(target).toBeDisabled();
    await expect(target.locator("svg")).toHaveCount(0);
  });

  test("effort command values become a thinking menu sent as that command", async ({ page }) => {
    const availableCommands = [{ name: "effort", description: "Set effort", input: { hint: "low | medium | high" } }];
    const mock = newAgentMock({
      initialEvents: [{ kind: "commands", data: { sessionUpdate: "available_commands_update", availableCommands } }],
    });
    await openAgentSession(page, mock);
    await page.getByRole("button", { name: "Task actions" }).click();
    await page.getByRole("button", { name: "Model and thinking" }).click();
    await page.getByLabel("Thinking", { exact: true }).selectOption("high");
    await expect.poll(() => mock.prompts).toEqual(["/effort high"]);
    await expect(page.getByTestId("message-user")).toHaveCount(0);
  });

  test("hidden controls: an agent with no commands shows no command list", async ({ page }) => {
    const mock = newAgentMock();
    await openAgentSession(page, mock);
    await page.getByLabel("Message").fill("/");
    await expect(page.getByTestId("command-list")).toHaveCount(0);
    await expect(page.getByLabel("Thinking", { exact: true })).toHaveCount(0);
    await expect(page.getByLabel("Model", { exact: true })).toHaveCount(0);
  });

  test("a running session is recovered after reload and streams its text once", async ({ page }) => {
    const mock = newAgentMock();
    const id = await openAgentSession(page, mock);
    await page.getByLabel("Message").fill("Hi");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page.getByTestId("message-user")).toHaveText("Hi");
    pushEvent(mock, id, "text", { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Hello" } });
    await expect(page.getByTestId("message-assistant")).toHaveText("Hello");
    await page.reload();
    await expect(page.getByTestId("message-user")).toHaveText("Hi");
    await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
    mock.sessions[0].state = "ready";
    pushEvent(mock, id, "text", { sessionUpdate: "agent_message_chunk", content: { type: "text", text: " there" } });
    pushEvent(mock, id, "done", { stopReason: "end_turn" });
    await expect(page.getByTestId("message-assistant")).toHaveText("Hello there");
    await expect(page.getByRole("button", { name: "Stop" })).toHaveCount(0);
  });

  test("changing local model while another holds it asks before closing that session", async ({ page }) => {
    const mock = newAgentMock({
      createFailures: [{ status: 409, code: "session_conflict", message: "close the active session" }],
    });
    await setup(page, mock);
    const held = openSession(mock);
    mock.sessions[0].modelId = "other-model";
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByRole("button", { name: /qwen-3\.8/ }).click();
    await page.getByLabel("Message").fill("First task");
    await page.getByRole("button", { name: "Send" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("other-model");
    await dialog.getByRole("button", { name: "End it and load" }).click();
    await expect(page.getByTestId("session-header")).toContainText("qwen-3.8");
    expect(mock.closed).toEqual([held]);
  });

  test("no agent choice chats with a ready engine and sends the reported reasoning", async ({ page }) => {
    const mock = newAgentMock({
      models: [{ engineId: "e1", engineName: "LM Studio", id: "qwen-3.8", reasoningOptions: ["off", "high"] }],
    });
    await setup(page, mock);
    let sent: Record<string, unknown> = {};
    await page.route("**/api/v1/chat", (route) => {
      sent = route.request().postDataJSON() as Record<string, unknown>;
      mock.work = [{ id: "m1", kind: "model", agentId: "e1", agentName: "LM Studio", modelId: "qwen-3.8", title: "Hi", state: "ready", createdAt: "2026-11-03T09:00:00Z", updatedAt: "2026-11-03T09:00:00Z", endedAt: null }];
      return route.fulfill({ contentType: "text/event-stream", body: 'event: work\ndata: {"id":"m1"}\n\nevent: delta\ndata: "ok"\n\nevent: done\ndata: null\n\n' });
    });
    await page.goto("/#/");
    await page.locator(".composer-target").click();
    await page.getByTestId("engine-choice").click();
    await page.getByLabel("Model", { exact: true }).selectOption("qwen-3.8");
    await page.getByLabel("Thinking", { exact: true }).selectOption("high");
    await page.getByRole("button", { name: "Use this model" }).click();
    await page.getByLabel("Message").fill("Hi");
    await page.getByRole("button", { name: "Send", exact: true }).click();
    await expect(page.getByTestId("message-assistant")).toHaveText("ok");
    expect(sent).toMatchObject({ engineId: "e1", model: "qwen-3.8", reasoning: "high" });
    await page.getByLabel("Message").fill("Next");
    await page.getByRole("button", { name: "Send", exact: true }).click();
    await expect(page.getByTestId("message-user")).toHaveCount(2);
    expect(sent).toMatchObject({ workId: "m1", reasoning: "high" });
  });
});

test.describe("setup area", () => {
  for (const template of ["Claude Code", "Claude Code + local model"]) {
    for (const host of ["pi", "pc"] as const) {
      test(`${template} preserves the selected ${host} host for testing and saving`, async ({ page }) => {
        const mock = newAgentMock({ agents: [] });
        await setup(page, mock);
        await page.goto("/#/settings/assistants/new");
        const runsOn = page.getByLabel("Runs on");
        await runsOn.selectOption("pi");
        await runsOn.selectOption(host);
        await page.getByRole("button", { name: template, exact: true }).click();
        await expect(runsOn).toHaveValue(host);
        await page.getByRole("button", { name: "Test", exact: true }).click();
        await expect(page.getByTestId("test-result")).toBeVisible();
        expect(mock.tested[0]).toMatchObject({ name: template, host, start: claude.start });
        await page.getByRole("button", { name: "Save", exact: true }).click();
        await page.getByRole("dialog").getByRole("button", { name: "Save", exact: true }).click();
        await expect(page.getByTestId("agent-row")).toContainText(host === "pc" ? "Computer" : "Raspberry Pi");
        expect(mock.saved[0]).toMatchObject({ name: template, host, confirmed: true });
        await page.getByRole("button", { name: "Edit", exact: true }).click();
        await expect(runsOn).toHaveValue(host);
        const otherHost = host === "pi" ? "pc" : "pi";
        await runsOn.selectOption(otherHost);
        await page.getByRole("button", { name: "Save", exact: true }).click();
        await page.getByRole("dialog").getByRole("button", { name: "Save", exact: true }).click();
        await expect(page.getByTestId("agent-row")).toContainText(otherHost === "pc" ? "Computer" : "Raspberry Pi");
        expect(mock.saved[1]).toMatchObject({ host: otherHost, confirmed: true });
      });
    }
  }

  test("templates keep their default host until a host is explicitly selected", async ({ page }) => {
    await setup(page, newAgentMock({ agents: [] }));
    await page.goto("/#/settings/assistants/new");
    await page.getByRole("button", { name: "Hermes", exact: true }).click();
    await expect(page.getByLabel("Runs on")).toHaveValue("pi");
    await page.getByRole("button", { name: "Claude Code", exact: true }).click();
    await expect(page.getByLabel("Runs on")).toHaveValue("pc");
  });

  test("drawer navigation and old setup links use the new product", async ({ page }) => {
    await setup(page, newAgentMock());
    await page.goto("/#/engines");
    await expect(page.getByRole("button", { name: "Add local model" })).toBeVisible();
    await page.getByRole("button", { name: "Back", exact: true }).click();
    await page.getByTestId("open-drawer").click();
    const nav = page.getByRole("navigation", { name: "RaspAgent" });
    await expect(nav.getByRole("link")).toHaveText(["New task", "Send files", "Computer", "Settings"]);
    await nav.getByRole("link", { name: "Settings" }).click();
    await page.getByRole("link", { name: "AI assistants" }).click();
    await expect(page.getByRole("button", { name: "Add AI assistant" })).toBeVisible();
    await page.goto("/#/setup");
    await expect(page.getByRole("button", { name: "Add AI assistant" })).toBeVisible();
  });

  test("test button reports success and failure before saving", async ({ page }) => {
    const mock = newAgentMock({ agents: [] });
    await setup(page, mock);
    await page.goto("/#/agents");
    await page.getByRole("button", { name: "Add AI assistant" }).click();
    await page.getByLabel("Name", { exact: true }).fill("Broken");
    await page.getByText("Advanced", { exact: true }).click();
    await page.getByLabel("Command", { exact: true }).fill("not-a-command");
    mock.testResult = { ok: false, error: "executable not found", output: "not-a-command: not found" };
    await page.getByRole("button", { name: "Test" }).click();
    await expect(page.getByRole("alert")).toContainText("executable not found");
    await expect(page.getByTestId("test-output")).toContainText("not-a-command: not found");
    mock.testResult = {
      ok: true,
      agentName: "good-agent",
      agentVersion: "1.2.3",
      commandCount: 14,
      configOptions: [modelOption],
    };
    await page.getByRole("button", { name: "Test" }).click();
    const result = page.getByTestId("test-result");
    await expect(result).toContainText("good-agent");
    await expect(result).toContainText("14 commands");
    await expect(result).toContainText("Model");
    expect(mock.saved).toEqual([]);
    expect(mock.tested[0]).toMatchObject({ name: "Broken", start: "not-a-command", confirmed: true });
    expect(mock.tested[0]).not.toHaveProperty("id");
  });

  test("form hides commands under Advanced", async ({ page }) => {
    await setup(page, newAgentMock({ agents: [] }));
    await page.goto("/#/agents");
    await page.getByRole("button", { name: "Add AI assistant" }).click();
    await expect(page.getByLabel("Name", { exact: true })).toBeVisible();
    await expect(page.getByLabel("Command", { exact: true })).toBeHidden();
    await expect(page.getByLabel("Runs on")).toBeVisible();
    await expect(page.getByLabel("Working folder")).toBeHidden();
    await expect(page.getByText("may act without asking")).toBeVisible();
    await expect(page.getByText("your rights")).toBeVisible();
    await page.getByText("Advanced").click();
    await expect(page.getByLabel("Working folder")).toBeVisible();
    await expect(page.getByLabel("Attachment folder")).toBeVisible();
    await expect(page.getByLabel("Reasoning parameter")).toBeVisible();
  });

  test("duplicate opens an editable copy", async ({ page }) => {
    const mock = newAgentMock();
    await setup(page, mock);
    await page.goto("/#/agents");
    await page.getByRole("button", { name: "Duplicate" }).click();
    await expect(page.getByLabel("Name", { exact: true })).toHaveValue("Claude Code copy");
    await page.getByLabel("Name", { exact: true }).fill("Claude two");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page.getByTestId("agent-row").filter({ hasText: "Claude two" })).toBeVisible();
    expect(mock.agents).toHaveLength(2);
    expect(mock.saved[0]).not.toHaveProperty("id");
    expect(mock.saved[0]).toMatchObject({ name: "Claude two", confirmed: false });
  });

  test("env editor adds, removes and hides secret values", async ({ page }) => {
    const mock = newAgentMock();
    await setup(page, mock);
    await page.goto("/#/agents");
    await page.getByRole("button", { name: "Edit" }).click();
    await page.getByText("Advanced").click();

    const saved = page.getByLabel("Value for ANTHROPIC_AUTH_TOKEN");
    await expect(saved).toHaveAttribute("type", "password");
    await expect(saved).toHaveValue("");
    await expect(saved).toHaveAttribute("placeholder", "Saved. Type to replace it.");
    await expect(page.getByLabel("Value for ANTHROPIC_MODEL")).toHaveValue("{model}");

    await page.getByRole("button", { name: "Remove ANTHROPIC_MODEL" }).click();
    await page.getByRole("button", { name: "Add value" }).click();
    await page.getByLabel("Name of value 3").fill("MY_API_KEY");
    const added = page.getByLabel("Value for MY_API_KEY");
    await expect(added).toHaveAttribute("type", "password");
    await added.fill("hunter2");

    await page.getByRole("button", { name: "Save" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).not.toContainText("hunter2");
    await dialog.getByRole("button", { name: "Save" }).click();
    await expect(page.getByRole("button", { name: "Add AI assistant" })).toBeVisible();
    expect(mock.saved[0]).toMatchObject({
      confirmed: true,
      localModelEnv: { ANTHROPIC_BASE_URL: "{apiRoot}", ANTHROPIC_AUTH_TOKEN: "[set]", MY_API_KEY: "hunter2" },
    });
    expect(mock.saved[0].localModelEnv).not.toHaveProperty("ANTHROPIC_MODEL");
  });

  test("export then import restores agents and lists values to re-enter", async ({ page }) => {
    const mock = newAgentMock();
    await setup(page, mock);
    await page.goto("/#/settings/backup");
    await page.getByRole("button", { name: "Export" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("commands may contain secrets");
    const downloading = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Export" }).click();
    const download = await downloading;
    const text = await readFile(await download.path(), "utf8");
    expect(JSON.parse(text).agents[0].name).toBe("Claude Code");

    mock.agents = [];
    mock.importResult = { agents: 1, engines: 0, valuesToReenter: ["Claude Code: ANTHROPIC_AUTH_TOKEN"] };
    await page
      .getByLabel("Import")
      .setInputFiles({ name: "setup.json", mimeType: "application/json", buffer: Buffer.from(text) });
    await expect(page.getByTestId("import-result")).toContainText("Claude Code: ANTHROPIC_AUTH_TOKEN");
    await page.goto("/#/settings/assistants");
    await expect(page.getByTestId("agent-row").filter({ hasText: "Claude Code" })).toBeVisible();
    expect(mock.imported).toHaveLength(1);
  });

  test("a file that is not an export is refused without calling the Hub", async ({ page }) => {
    const mock = newAgentMock();
    await setup(page, mock);
    await page.goto("/#/settings/backup");
    await page
      .getByLabel("Import")
      .setInputFiles({ name: "x.json", mimeType: "application/json", buffer: Buffer.from("not json") });
    await expect(page.getByRole("alert")).toContainText("not a RaspAgent export");
    expect(mock.imported).toEqual([]);
  });
});
