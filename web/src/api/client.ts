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

export async function api<T>(path: string, init?: { method: string; body?: unknown }): Promise<T> {
  const response = await fetch(`/api/v1${path}`, {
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
