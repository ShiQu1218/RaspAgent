import { useEffect, useState } from "react";

export type RouteName = "new" | "work" | "files" | "computer" | "approvals" | "settings" | "topology" | "welcome";

export interface Route {
  name: RouteName;
  params: string[];
}

// Bookmarks and links from older versions keep working.
const REDIRECTS: Record<string, string> = {
  home: "computer",
  chat: "",
  setup: "settings/assistants",
  agents: "settings/assistants",
  engines: "settings/models",
  shares: "settings/folders",
  ai: "settings/external-ai",
  activity: "settings/activity",
};

const NAMES: RouteName[] = ["work", "files", "computer", "approvals", "settings", "topology", "welcome"];

/** A hand-edited or truncated link must not throw during render. */
export function safeDecode(part: string): string {
  try {
    return decodeURIComponent(part);
  } catch {
    return part;
  }
}

function pathOf(hash: string): string {
  const path = hash.replace(/^#\/?/, "").replace(/\/+$/, "");
  return REDIRECTS[path] ?? path;
}

export function parseRoute(hash: string): Route {
  const [first, ...params] = pathOf(hash).split("/");
  const name = NAMES.find((candidate) => candidate === first);
  return name ? { name, params: params.map(safeDecode) } : { name: "new", params: [] };
}

export function useRoute(): Route {
  const [hash, setHash] = useState(location.hash);
  useEffect(() => {
    const onChange = () => setHash(location.hash);
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return parseRoute(hash);
}

export function workHref(id: string): string {
  return `#/work/${encodeURIComponent(id)}`;
}
