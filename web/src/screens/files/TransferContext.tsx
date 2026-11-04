import { apiUrl } from "../../api/client";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { fill, useI18n } from "../../i18n";
import { Button } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { displayLocation, ensureFolder, fileQuery, foldersFor, joinPath, photoDay, photoName, sendFile, type FileLocation, type UploadSettings } from "./transfer";

export type TransferItem = { id: number; kind: "file" | "photo" | "folder"; name: string; files: File[]; phase: "queued" | "sending" | "done" | "failed" | "skipped"; percent: number; message?: string };
type Decision = { kind: "zip" | "replace" | "zip-conflict"; name: string; to: FileLocation; conflicts?: string[] };
type Transfers = { items: TransferItem[]; running: boolean; add: (kind: TransferItem["kind"], files: File[]) => void; remove: (id: number) => void; clear: () => void; cancel: () => void; start: (settings: UploadSettings, ids?: number[]) => void };
const Context = createContext<Transfers | null>(null);
const success = (status: number) => status >= 200 && status < 300;
const contentUrl = (to: FileLocation, name: string, overwrite: boolean) => apiUrl(`/files/content?${fileQuery(to.share, joinPath(to.folder, name), overwrite ? { overwrite: "true", confirmed: "true" } : {})}`);

export function TransferProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const f = t.files;
  const [items, setItems] = useState<TransferItem[]>([]);
  const [running, setRunning] = useState(false);
  const active = useRef(false);
  const nextId = useRef(0);
  const removed = useRef(new Set<number>());
  const controller = useRef<AbortController | null>(null);
  const [decision, setDecision] = useState<Decision | null>(null);
  const pending = useRef<((answer: string) => void) | null>(null);
  const patch = (id: number, update: Partial<TransferItem>) => setItems((current) => current.map((item) => item.id === id ? { ...item, ...update } : item));
  useEffect(() => {
    if (!running) return;
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [running]);
  const answer = (value: string) => { pending.current?.(value); pending.current = null; setDecision(null); };
  const ask = (kind: Decision["kind"], name: string, to: FileLocation, conflicts?: string[]) => new Promise<string>((resolve) => {
    pending.current = resolve;
    setDecision({ kind, name, to, conflicts });
  });
  const cancel = () => { controller.current?.abort(); answer("skip"); };
  const start = (settings: UploadSettings, ids?: number[]) => {
    if (active.current || !settings.defaultLocation || settings.defaultLocation.invalid) return;
    const queue = items.filter((item) => ids ? ids.includes(item.id) : item.phase === "queued");
    if (!queue.length) return;
    active.current = true;
    setRunning(true);
    const abort = new AbortController();
    controller.current = abort;
    const signal = abort.signal;
    const run = async () => {
      for (const item of queue) {
        if (removed.current.has(item.id)) continue;
        if (signal.aborted) { patch(item.id, { phase: "skipped", message: f.skipped }); continue; }
        patch(item.id, { phase: "sending", percent: 0, message: undefined });
        let to = settings.defaultLocation!;
        try {
          if (item.kind === "photo") {
            if (settings.cameraLocation && !settings.cameraLocation.invalid) to = settings.cameraLocation;
            if (settings.cameraDatedSubfolder) {
              to = { ...to, folder: joinPath(to.folder, photoDay(item.files[0])) };
              await ensureFolder(to.share, to.folder);
            }
          }
          const paths = item.files.map((file) => item.kind === "folder" ? file.webkitRelativePath || file.name : file.name);
          if (item.kind === "folder") for (const folder of foldersFor(paths)) {
            if (signal.aborted) break;
            await ensureFolder(to.share, joinPath(to.folder, folder));
          }
          let skipped = 0;
          let failed = 0;
          for (const [index, file] of item.files.entries()) {
            if (signal.aborted) break;
            const progress = (percent: number) => patch(item.id, { percent: Math.round((index * 100 + percent) / item.files.length) });
            const put = (name: string, overwrite = false) => sendFile(contentUrl(to, name, overwrite), file, "application/octet-stream", progress, signal);
            let result;
            let extracted = false;
            let name = paths[index];
            if (item.kind === "photo") {
              for (let attempt = 1; attempt <= 99; attempt++) {
                name = photoName(file, attempt);
                result = await put(name);
                if (signal.aborted || result.status !== 409) break;
              }
            } else {
              const choice = name.toLowerCase().endsWith(".zip") && item.kind !== "folder" ? await ask("zip", name, to) : "keep";
              if (choice === "skip" || signal.aborted) { skipped++; continue; }
              if (choice === "extract") {
                extracted = true;
                const extract = (overwrite: boolean) => sendFile(apiUrl(`/files/archive?${fileQuery(to.share, to.folder, overwrite ? { overwrite: "true", confirmed: "true" } : {})}`), file, "application/zip", progress, signal);
                result = await extract(false);
                if (result.status === 409 && !signal.aborted) {
                  let conflicts: string[] = [];
                  try { const values: unknown = JSON.parse(result.body).error?.conflicts; if (Array.isArray(values)) conflicts = values.map(String); } catch { /* A malformed response still requires confirmation. */ }
                  if (await ask("zip-conflict", name, to, conflicts) === "replace" && !signal.aborted) result = await extract(true);
                  else { skipped++; continue; }
                }
              } else {
                result = await put(name);
                if (result.status === 409 && !signal.aborted) {
                  if (await ask("replace", name, to) === "replace" && !signal.aborted) result = await put(name, true);
                  else { skipped++; continue; }
                }
              }
            }
            if (!result || !success(result.status)) failed++;
            patch(item.id, { message: fill(extracted ? f.extracted : f.uploadedTo, { name, to: displayLocation(to) }) });
          }
          if (signal.aborted) patch(item.id, { phase: "skipped", message: f.skipped });
          else if (failed) patch(item.id, { phase: "failed", message: fill(f.failed, { name: item.name }) });
          else patch(item.id, { phase: skipped ? "skipped" : "done", percent: 100, ...(skipped ? { message: f.skipped } : {}) });
        } catch { patch(item.id, { phase: signal.aborted ? "skipped" : "failed", message: signal.aborted ? f.skipped : fill(f.failed, { name: item.name }) }); }
      }
      active.current = false;
      setRunning(false);
      window.dispatchEvent(new Event("files-changed"));
    };
    void run();
  };
  const add = (kind: TransferItem["kind"], files: File[]) => {
    const groups = kind === "folder" ? [files] : files.map((file) => [file]);
    const added = groups.filter((group) => group.length).map((group) => ({ id: ++nextId.current, kind, files: group, name: kind === "folder" ? group[0].webkitRelativePath.split("/")[0] || group[0].name : group[0].name, phase: "queued" as const, percent: 0 }));
    setItems((current) => [...current, ...added]);
  };
  return <Context.Provider value={{ items, running, add, start, cancel, remove: (id) => { if (items.some((item) => item.id === id && item.phase === "queued")) { removed.current.add(id); setItems((current) => current.filter((item) => item.id !== id)); } }, clear: () => { if (!active.current) { setItems([]); removed.current.clear(); } } }}>
    {children}
    {decision && <Sheet title={decision.kind === "replace" ? fill(f.replaceTitle, { name: decision.name }) : decision.kind === "zip-conflict" ? f.extractConflictTitle : decision.name} onClose={() => answer("skip")}>
      <p>{decision.kind === "zip" ? fill(f.extractBody, { to: displayLocation(decision.to) }) : f.replaceBody}</p>
      {decision.conflicts && <pre className="mono">{decision.conflicts.join("\n")}</pre>}
      <div className="sheet-actions"><Button autoFocus onClick={() => answer("skip")}>{t.action.cancel}</Button>{decision.kind === "zip" && <Button onClick={() => answer("keep")}>{f.keepZip}</Button>}<Button variant={decision.kind === "zip" ? "primary" : "danger"} onClick={() => answer(decision.kind === "zip" ? "extract" : "replace")}>{decision.kind === "zip" ? f.extract : decision.kind === "replace" ? f.replace : f.replaceThem}</Button></div>
    </Sheet>}
  </Context.Provider>;
}
export function useTransfers() {
  const context = useContext(Context);
  if (!context) throw new Error("useTransfers requires TransferProvider");
  return context;
}
