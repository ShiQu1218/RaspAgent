import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { sendModel, seedModel, useModelStream } from "./modelStream";
import { initialState, reduceSession } from "./sessionState";

const hooks = vi.hoisted(() => ({ unsubscribe: () => {}, snapshot: () => undefined as unknown }));
vi.mock("react", () => ({
  useCallback: (callback: unknown) => callback,
  useSyncExternalStore: (subscribe: (listener: () => void) => () => void, snapshot: () => unknown) => {
    hooks.unsubscribe = subscribe(() => {});
    hooks.snapshot = snapshot;
    return snapshot();
  },
}));

beforeEach(() => { vi.stubGlobal("window", new EventTarget()); vi.stubGlobal("location", { search: "" }); });
afterEach(() => { hooks.unsubscribe(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it("reads fragmented CRLF events and identifies the task before its response", async () => {
  const encoder = new TextEncoder();
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(new ReadableStream({
    start(controller) {
      for (const chunk of ['event: wo', 'rk\r\ndata: {"id":"fragmented"}\r', '\n\r\nevent: delta\r\ndata: "hello"\r\n\r\nevent: done\r\ndata: null\r\n\r\n']) controller.enqueue(encoder.encode(chunk));
      controller.close();
    },
  })));
  const onWork = vi.fn();
  await sendModel({ engineId: "e1", messages: [{ role: "user", content: "Hi" }] }, onWork);
  expect(onWork).toHaveBeenCalledExactlyOnceWith("fragmented");
});

it("reports a truncated response instead of marking it successful", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('event: work\ndata: {"id":"truncated"}\n\nevent: delta\ndata: "partial"\n\n'));
  await expect(sendModel({ engineId: "e1", messages: [{ role: "user", content: "Hi" }] }, () => undefined)).rejects.toThrow("stream_interrupted");
});

it("releases loaded history when its last reader leaves", async () => {
  useModelStream("history");
  seedModel("history", initialState());
  expect(hooks.snapshot()).toBeDefined();
  hooks.unsubscribe();
  await Promise.resolve();
  expect(hooks.snapshot()).toBeUndefined();
});

it("keeps an unseen background stream until completion then releases it", async () => {
  vi.useFakeTimers();
  const encoder = new TextEncoder();
  let stream!: ReadableStreamDefaultController<Uint8Array>;
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(new ReadableStream({ start(controller) { stream = controller; } })));
  const onWork = vi.fn();
  const response = sendModel({ engineId: "e1", messages: [{ role: "user", content: "Hi" }] }, onWork);
  stream.enqueue(encoder.encode('event: work\ndata: {"id":"background"}\n\n'));
  await vi.waitFor(() => expect(onWork).toHaveBeenCalled());
  useModelStream("background");
  hooks.unsubscribe();
  expect(hooks.snapshot()).toBeDefined();
  stream.enqueue(encoder.encode('event: delta\ndata: "reply"\n\nevent: done\ndata: null\n\n'));
  stream.close();
  await response;
  expect(hooks.snapshot()).toBeDefined();
  await vi.advanceTimersByTimeAsync(60_000);
  expect(hooks.snapshot()).toBeUndefined();
  vi.useRealTimers();
});

it("keeps the selected reasoning until the first task view subscribes", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('event: work\ndata: {"id":"first-view"}\n\nevent: done\ndata: null\n\n'));
  await sendModel({ engineId: "e1", reasoning: "high", messages: [{ role: "user", content: "Hi" }] }, () => undefined);
  expect(useModelStream("first-view")?.reasoning).toBe("high");
  hooks.unsubscribe();
  await Promise.resolve();
  expect(hooks.snapshot()).toBeUndefined();
});

it("keeps history when StrictMode immediately resubscribes", async () => {
  useModelStream("strict-mode");
  seedModel("strict-mode", initialState());
  hooks.unsubscribe();
  useModelStream("strict-mode");
  await Promise.resolve();
  expect(hooks.snapshot()).toBeDefined();
});

it("keeps preceding messages when leaving before a later turn starts streaming", async () => {
  useModelStream("later-turn");
  seedModel("later-turn", reduceSession(initialState(), { type: "event", event: { seq: 1, kind: "prompt", data: { text: "First" } } }));
  let respond!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockReturnValue(new Promise((resolve) => { respond = resolve; }));
  const response = sendModel({ workId: "later-turn", engineId: "e1", messages: [{ role: "user", content: "Second" }] }, () => undefined);
  hooks.unsubscribe();
  await Promise.resolve();
  expect(hooks.snapshot()).toBeUndefined();
  respond(new Response('event: work\ndata: {"id":"later-turn"}\n\nevent: done\ndata: null\n\n'));
  await response;
  expect(useModelStream("later-turn")?.state.timeline.filter((item) => item.type === "user").map((item) => item.text)).toEqual(["First", "Second"]);
});
