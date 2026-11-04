import type { components } from "./schema";

export type Status = components["schemas"]["Status"];
export type PcStatus = components["schemas"]["PcStatus"];
export type PcState = components["schemas"]["PcState"];

export class ApiError extends Error {
  constructor(
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

export const selectedComputer = () => new URLSearchParams(location.search).get("computer") ?? "1";

export function computerStorageKey(key: string): string {
  const id = selectedComputer();
  return id === "1" ? key : `computer:${id}:${key}`;
}

export function apiUrl(path: string, computer: string | number = selectedComputer()): string {
  const id = String(computer);
  return `/api/v1${path}${id === "1" ? "" : `${path.includes("?") ? "&" : "?"}computer=${encodeURIComponent(id)}`}`;
}

export async function api<T>(path: string, init?: { method?: string; body?: unknown; computer?: number }): Promise<T> {
  const response = await fetch(apiUrl(path, init?.computer), {
    method: init?.method ?? "GET",
    headers: init?.body === undefined ? undefined : { "Content-Type": "application/json" },
    body: init?.body === undefined ? undefined : JSON.stringify(init.body),
  });
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw new ApiError(body?.error?.code ?? `http_${response.status}`, body?.error?.message ?? response.statusText);
  }
  // 202 and 204 answers from the Hub have no body.
  const text = await response.text();
  return (text ? JSON.parse(text) : undefined) as T;
}
