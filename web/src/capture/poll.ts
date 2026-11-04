export type FrameState = "disabled" | "no_device" | "stream_failed" | "no_signal" | "signal" | "unverified";
export function pollFrames(path: string, update: (url: string | null, state: FrameState) => void): () => void {
  let stopped = false, generation = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let controller: AbortController | undefined;
  let url: string | null = null, pending: string | null = null;
  let loading: HTMLImageElement | null = null;
  const release = () => { if (pending) URL.revokeObjectURL(pending); pending = null; if (url) URL.revokeObjectURL(url); url = null; if (loading) { loading.onload = loading.onerror = null; loading.src = ""; loading = null; } };
  const run = async () => {
    if (stopped || document.hidden) return;
    const current = generation;
    controller = new AbortController();
    try {
      const response = await fetch(path, { signal: controller.signal, cache: "no-store" });
      if (!response.ok) {
        const body = await response.json().catch(() => null);
        throw new Error(body?.error?.code ?? "stream_failed");
      }
      const blob = await response.blob();
      if (stopped || current !== generation) return;
      const next = URL.createObjectURL(blob);
      const image = new Image(); loading = image;
      image.onload = () => {
        loading = null; pending = null;
        if (stopped || current !== generation) { URL.revokeObjectURL(next); return; }
        if (url) URL.revokeObjectURL(url);
        url = next;
        const state = response.headers.get("X-Capture-State");
        update(url, state === "no_signal" || state === "signal" ? state : "unverified");
        timer = setTimeout(() => void run(), 200);
      };
      image.onerror = () => { loading = null; URL.revokeObjectURL(next); failed("stream_failed", current); };
      // Keep the pending URL reachable so hiding or unmounting releases it too.
      pending = next;
      image.src = next;
    } catch (error) { failed(error instanceof Error ? error.message : "stream_failed", current); }
  };
  const failed = (state: string, current: number) => {
    if (stopped || current !== generation) return;
    release(); update(null, state === "computer_not_found" ? "disabled" : ["disabled", "no_device", "no_signal"].includes(state) ? state as FrameState : "stream_failed");
    timer = setTimeout(() => void run(), 5000);
  };
  const suspend = () => { generation++; clearTimeout(timer); controller?.abort(); release(); };
  const visibility = () => { suspend(); if (!document.hidden && !stopped) void run(); };
  document.addEventListener("visibilitychange", visibility);
  void run();
  return () => { stopped = true; suspend(); document.removeEventListener("visibilitychange", visibility); };
}
