import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";

export type FileLocation = components["schemas"]["FileLocation"];
export type UploadSettings = components["schemas"]["UploadSettings"];

export const joinPath = (folder: string, name: string) => (folder ? `${folder}/${name}` : name);

type Share = components["schemas"]["Share"];

export function locationForPath(path: string, shares: Share[]): FileLocation | null {
  const normalized = path.replace(/\\/g, "/").replace(/\/+$/, "");
  const candidates = shares.map((share) => ({ share, root: share.path.replace(/\\/g, "/").replace(/\/+$/, "") }))
    .sort((a, b) => b.root.length - a.root.length);
  for (const { share, root } of candidates) {
    if (normalized.toLowerCase() === root.toLowerCase() || normalized.toLowerCase().startsWith(`${root.toLowerCase()}/`)) {
      return { share: share.name, folder: normalized.slice(root.length).replace(/^\//, "") };
    }
  }
  return null;
}

export function shareForPath(path: string, shares: Share[]): Share {
  const base = path.replace(/[\\/]+$/, "").split(/[\\/]/).at(-1)!.replace(/:$/, "").slice(0, 64);
  let name = base;
  for (let suffix = 2; shares.some((share) => share.name.toLowerCase() === name.toLowerCase()); suffix++) {
    const ending = ` ${suffix}`;
    name = base.slice(0, 64 - ending.length) + ending;
  }
  return { name, path };
}

export const displayLocation = ({ share, folder }: FileLocation) => [share, ...folder.split("/").filter(Boolean)].join(" / ");

export function fileQuery(share: string, path: string, extra: Record<string, string> = {}): string {
  return new URLSearchParams({ share, ...(path ? { path } : {}), ...extra }).toString();
}

const pad = (value: number) => String(value).padStart(2, "0");

/** The day a photo was taken, as a folder name, in the phone's timezone. */
export function photoDay(file: File): string {
  const taken = new Date(file.lastModified);
  return `${taken.getFullYear()}-${pad(taken.getMonth() + 1)}-${pad(taken.getDate())}`;
}

/** Cameras reuse names like image.jpg, so photos are named from the time they were taken. */
export function photoName(file: File, attempt = 1): string {
  const taken = new Date(file.lastModified);
  const stamp =
    `${taken.getFullYear()}${pad(taken.getMonth() + 1)}${pad(taken.getDate())}` +
    `-${pad(taken.getHours())}${pad(taken.getMinutes())}${pad(taken.getSeconds())}`;
  const extension = file.name.includes(".") ? file.name.slice(file.name.lastIndexOf(".")).toLowerCase() : ".jpg";
  return `photo-${stamp}${attempt > 1 ? `-${attempt}` : ""}${extension}`;
}

export interface SendResult {
  status: number;
  body: string;
}

/** XMLHttpRequest because fetch still cannot report upload progress. */
export function sendFile(url: string, file: File, contentType: string, onProgress: (percent: number) => void, signal?: AbortSignal): Promise<SendResult> {
  return new Promise((resolve) => {
    const request = new XMLHttpRequest();
    request.open("PUT", url);
    request.setRequestHeader("Content-Type", contentType);
    request.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(Math.round((event.loaded / event.total) * 100));
    };
    request.onload = () => resolve({ status: request.status, body: request.responseText });
    request.onerror = () => resolve({ status: 0, body: "" });
    request.onabort = () => resolve({ status: 0, body: "" });
    const abort = () => request.abort();
    signal?.addEventListener("abort", abort, { once: true });
    request.onloadend = () => signal?.removeEventListener("abort", abort);
    if (signal?.aborted) { resolve({ status: 0, body: "" }); return; }
    request.send(file);
  });
}

/** Creates a folder if it is missing. A folder that already exists is what the caller wanted. */
export async function ensureFolder(share: string, path: string): Promise<void> {
  try {
    await api(`/files/folder?${fileQuery(share, path)}`, { method: "POST" });
  } catch (error) {
    if (!(error instanceof ApiError && error.code === "file_exists")) throw error;
  }
}

/** Every folder a set of relative file paths needs, parents first. */
export function foldersFor(paths: string[]): string[] {
  const folders = new Set<string>();
  for (const path of paths) {
    const parts = path.split("/").slice(0, -1);
    parts.forEach((_, index) => folders.add(parts.slice(0, index + 1).join("/")));
  }
  return [...folders].sort((a, b) => a.split("/").length - b.split("/").length);
}

/** iPhone Safari has the property but offers no folder selection, so a zip is the way in there. */
export function canPickFolders(): boolean {
  const iOS = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  return !iOS && "webkitdirectory" in HTMLInputElement.prototype;
}
