import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { sendModel } from "./modelStream";

beforeEach(() => { vi.stubGlobal("window", new EventTarget()); vi.stubGlobal("location", { search: "" }); });
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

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
