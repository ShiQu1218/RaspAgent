import { afterEach, expect, it, vi } from "vitest";
import { pollFrames } from "./poll";

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });
it("waits for image load, backs off on errors, and stops on hide and cleanup", async () => {
  vi.useFakeTimers();
  const doc = new EventTarget() as EventTarget & { hidden: boolean }; doc.hidden = false;
  vi.stubGlobal("document", doc);
  const fetcher = vi.fn().mockResolvedValue(new Response("", { status: 503 })); vi.stubGlobal("fetch", fetcher);
  const update = vi.fn(); const stop = pollFrames("/frame", update);
  await vi.advanceTimersByTimeAsync(0); expect(fetcher).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(4999); expect(fetcher).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(2);
  doc.hidden = true; doc.dispatchEvent(new Event("visibilitychange"));
  await vi.advanceTimersByTimeAsync(10000); expect(fetcher).toHaveBeenCalledTimes(2);
  doc.hidden = false; doc.dispatchEvent(new Event("visibilitychange"));
  await vi.advanceTimersByTimeAsync(0); expect(fetcher).toHaveBeenCalledTimes(3);
  stop(); await vi.advanceTimersByTimeAsync(10000); expect(fetcher).toHaveBeenCalledTimes(3);
});
it("loads each object URL before the next request and revokes it on stop", async () => {
 vi.useFakeTimers(); const doc = new EventTarget() as EventTarget & { hidden: boolean }; doc.hidden = false; vi.stubGlobal("document", doc);
 const fetcher=vi.fn().mockImplementation(() => Promise.resolve({ok:true,blob:async()=>new Blob(["synthetic"]),headers:new Headers({"X-Capture-State":"signal"})}));vi.stubGlobal("fetch",fetcher);
 let image: { onload?: () => void; src?: string } = {};vi.stubGlobal("Image", class { constructor(){ image=this; } });
 const create=vi.spyOn(URL,"createObjectURL").mockReturnValue("blob:synthetic");const revoke=vi.spyOn(URL,"revokeObjectURL").mockImplementation(()=>{});
 const update=vi.fn();const stop=pollFrames("/frame",update);await vi.advanceTimersByTimeAsync(1000);expect(fetcher).toHaveBeenCalledTimes(1);expect(update).not.toHaveBeenCalled();image.onload?.();await vi.advanceTimersByTimeAsync(200);expect(fetcher).toHaveBeenCalledTimes(2);stop();expect(revoke).toHaveBeenCalledWith("blob:synthetic");create.mockRestore();revoke.mockRestore();
});
