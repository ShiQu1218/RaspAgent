import { win32 } from "node:path";
import type { Page } from "@playwright/test";
import type { components } from "../../src/api/schema";

type Schemas = components["schemas"];

export const emptyHost: Schemas["HostMetrics"] = {
  cpuPercent: 12,
  cpuTempC: null,
  memoryUsedBytes: 8 * 1024 ** 3,
  memoryTotalBytes: 32 * 1024 ** 3,
  netRxBytesPerSec: 2048,
  netTxBytesPerSec: 1024,
  throttled: null,
  disks: [{ mount: "C:", usedBytes: 500 * 1024 ** 3, totalBytes: 2000 * 1024 ** 3 }],
  apps: [],
  gpu: null,
};

export async function mockMetrics(page: Page, snapshot: Partial<Schemas["MetricsSnapshot"]> = {}) {
  const body = {
    collectedAt: new Date().toISOString(),
    stale: false,
    pc: emptyHost,
    pi: { ...emptyHost, disks: [] },
    ...snapshot,
  };
  await page.route("**/api/v1/metrics", (route) =>
    route.fulfill({ contentType: "text/event-stream", body: `event: metrics\ndata: ${JSON.stringify(body)}\n\n` }),
  );
}

export const lmStudio: Schemas["EngineDefinition"] = {
  name: "LM Studio",
  host: "pc",
  type: "openai-api",
  start: "lms server start",
  stop: "lms server stop",
  healthUrl: "http://127.0.0.1:1234/v1/models",
  apiBase: "http://127.0.0.1:1234/v1",
};

export interface EngineMock {
  engines: Schemas["Engine"][];
  saved: Schemas["EngineInput"][];
}

export async function mockEngines(page: Page, engines: Schemas["Engine"][] = []): Promise<EngineMock> {
  const mock: EngineMock = { engines, saved: [] };
  await page.route("**/api/v1/engines", async (route) => {
    if (route.request().method() === "POST") {
      const input = route.request().postDataJSON() as Schemas["EngineInput"];
      mock.saved.push(input);
      const engine = { ...input, id: `e${mock.engines.length + 1}`, status: { state: "stopped" as const } };
      mock.engines.push(engine);
      return route.fulfill({ status: 201, json: engine });
    }
    return route.fulfill({ json: mock.engines });
  });
  await page.route("**/api/v1/engines/*", async (route) => {
    const input = route.request().postDataJSON() as Schemas["EngineInput"];
    mock.saved.push(input);
    const id = new URL(route.request().url()).pathname.split("/").pop()!;
    mock.engines = mock.engines.map((engine) => (engine.id === id ? { ...engine, ...input } : engine));
    return route.fulfill({ json: mock.engines.find((engine) => engine.id === id) });
  });
  await page.route("**/api/v1/engines/templates", (route) => route.fulfill({ json: [lmStudio] }));
  await page.route("**/api/v1/engines/*/logs", (route) => route.fulfill({ json: ["port 1234 is already in use"] }));
  await page.route("**/api/v1/engines/*/models", (route) => route.fulfill({ json: ["qwen-3.8"] }));
  return mock;
}

export const readyEngine: Schemas["Engine"] = { ...lmStudio, id: "e1", status: { state: "ready" } };
export const failedEngine: Schemas["Engine"] = {
  ...lmStudio,
  id: "e1",
  status: { state: "failed", error: "exited with code 1", exitCode: 1 },
};

export async function mockChat(page: Page, events: string[]) {
  await page.route("**/api/v1/chat", (route) =>
    route.fulfill({ contentType: "text/event-stream", body: events.join("") }),
  );
}

export const delta = (text: string) => `event: delta\ndata: ${JSON.stringify(text)}\n\n`;
export const done = "event: done\ndata: null\n\n";
export const chatError = (message: string) => `event: error\ndata: ${JSON.stringify({ message })}\n\n`;

export interface FileMock {
  uploads: string[];
  uploadStatus: number[];
}

export async function mockFiles(page: Page, names: string[]): Promise<FileMock> {
  await mockBrowse(page);
  const mock: FileMock = { uploads: [], uploadStatus: [] };
  await page.route("**/api/v1/shares", (route) => route.fulfill({ json: [{ name: "Shared", path: "D:\\Shared" }] }));
  await page.route("**/api/v1/files?*", (route) =>
    route.fulfill({
      json: names.map((name) => ({ name, isDir: false, sizeBytes: 2048, modifiedAt: "2026-11-03T09:00:00Z" })),
    }),
  );
  await page.route("**/api/v1/files/content?*", async (route) => {
    mock.uploads.push(new URL(route.request().url()).search);
    const status = mock.uploadStatus.shift() ?? 201;
    if (status === 201) {
      return route.fulfill({
        status,
        json: { name: "new.txt", isDir: false, sizeBytes: 3, modifiedAt: "2026-11-03T09:00:00Z" },
      });
    }
    return route.fulfill({ status, json: { error: { code: status === 409 ? "conflict" : "failed", message: "no" } } });
  });
  return mock;
}

export async function mockBrowse(page: Page) {
  const mock = {
    folders: {
      "": ["D:\\"],
      "D:\\": ["Shared", "Photos", "Work", "Outside"],
      "D:\\Shared": ["Inbox", "Reports"],
      "D:\\Work": ["Reports"],
    } as Record<string, string[]>,
    created: [] as string[],
  };
  await page.route("**/api/v1/browse?*", (route) => {
    const path = new URL(route.request().url()).searchParams.get("path") ?? "";
    const parent = path ? win32.dirname(path) : "";
    return route.fulfill({ json: { path, parent: parent === path ? "" : parent, folders: (mock.folders[path] ?? []).map((name) => ({ name, path: path ? win32.join(path, name) : name })) } });
  });
  await page.route("**/api/v1/browse/folder?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    const path = query.get("path")!;
    const name = query.get("name")!;
    const code = name === "CON" ? "invalid_name" : mock.folders[path]?.includes(name) ? "file_exists" : null;
    if (code) return route.fulfill({ status: code === "file_exists" ? 409 : 400, json: { error: { code, message: code } } });
    mock.folders[path] = [...(mock.folders[path] ?? []), name];
    const full = win32.join(path, name);
    mock.created.push(full);
    return route.fulfill({ status: 201, json: { name, path: full } });
  });
  return mock;
}
