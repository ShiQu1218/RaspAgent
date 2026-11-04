import { afterEach, expect, it, vi } from "vitest";
import { api, apiUrl, computerStorageKey } from "./client";

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it("preserves legacy URLs and scopes queries, streams and downloads to the selected computer", async () => {
  vi.stubGlobal("location", { search: "" });
  expect(apiUrl("/status")).toBe("/api/v1/status");
  expect(computerStorageKey("work:options:a1")).toBe("work:options:a1");
  vi.stubGlobal("location", { search: "?computer=2" });
  expect(computerStorageKey("work:options:a1")).toBe("computer:2:work:options:a1");
  expect(computerStorageKey("work:target")).toBe("computer:2:work:target");
  expect(apiUrl("/status/events")).toBe("/api/v1/status/events?computer=2");
  expect(apiUrl("/files/content?share=docs&path=report.txt")).toBe("/api/v1/files/content?share=docs&path=report.txt&computer=2");
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}"));
  await api("/power/shutdown", { method: "POST", body: { confirmed: true } });
  expect(fetch).toHaveBeenCalledWith("/api/v1/power/shutdown?computer=2", expect.objectContaining({ method: "POST", body: '{"confirmed":true}' }));
});
