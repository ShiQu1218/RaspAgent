import { useEffect, useRef, useState } from "react";
import { api } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { Button } from "../../ui/primitives";

type Input = components["schemas"]["ClaudeAuthInput"];
type Status = components["schemas"]["ClaudeAuthStatus"];

export function ClaudeLogin({ host }: { host: Input["host"] }) {
  const { t } = useI18n();
  const f = t.agents.login;
  const [login, setLogin] = useState<Status | null>(null);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const current = useRef<Status | null>(null);
  const mounted = useRef(true);
  const request = (action: Input["action"], id?: string, code?: string) =>
    api<Status>("/agents/claude-auth", { method: "POST", body: { host, action, ...(id ? { id } : {}), ...(code ? { code } : {}) } satisfies Input });

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const pending = current.current;
      if (pending && ["starting", "installing", "awaiting-code", "verifying"].includes(pending.state)) {
        void request("cancel", pending.id).catch(() => {});
      }
    };
  }, [host]);

  const act = async (action: Input["action"]) => {
    setBusy(true);
    setError(false);
    const submitted = code.trim();
    setCode("");
    try {
      const next = await request(action, action === "start" ? undefined : login?.id, action === "code" ? submitted : undefined);
      if (!mounted.current) {
        if (action === "start") void request("cancel", next.id).catch(() => {});
        return;
      }
      current.current = next;
      setLogin(next);
    } catch {
      if (mounted.current) setError(true);
    } finally {
      if (mounted.current) setBusy(false);
    }
  };

  const active = !!login && ["starting", "installing", "awaiting-code", "verifying"].includes(login.state);
  useEffect(() => {
    if (!active || busy || !login) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await request("status", login.id);
        if (live) {
          current.current = next;
          setLogin(next);
          setError(false);
        }
      } catch {
        if (live) setError(true);
      } finally {
        if (live) timer = setTimeout(poll, 1000);
      }
    };
    timer = setTimeout(poll, 1000);
    return () => { live = false; clearTimeout(timer); };
  }, [login?.id, active, busy]);

  let authorizationURL: URL | null = null;
  try {
    const url = new URL(login?.url ?? "");
    const official = (["https://claude.ai", "https://platform.claude.com"].includes(url.origin) && url.pathname === "/oauth/authorize") || (url.origin === "https://claude.com" && url.pathname === "/cai/oauth/authorize");
    if (official && !url.username && !url.password) authorizationURL = url;
  } catch { /* Only official authorization URLs are offered as links. */ }

  return <section className="settings-stack" aria-label={f.title}>
    <h2 className="section-title">{f.title}</h2>
    <p className="meta">{fill(f.help, { host: host === "pc" ? t.pc : t.pi })}</p>
    {login && <p role="status">{f.state[login.state]}</p>}
    {login?.error && <p className="alert" role="alert">{login.error}</p>}
    {error && <p className="alert" role="alert">{f.failed}</p>}
    {login?.state === "awaiting-code" && authorizationURL && <>
      <a className="btn" href={authorizationURL.href} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer">{f.open}</a>
      <label className="field">{f.code}
        <input className="input mono" type="password" autoComplete="off" spellCheck={false} autoCapitalize="off" maxLength={4096} value={code} onChange={(event) => setCode(event.target.value)} onKeyDown={(event) => {
          if (event.key === "Enter") { event.preventDefault(); if (code.trim() && !busy) void act("code"); }
        }} />
      </label>
      <p className="meta">{f.codeHelp}</p>
      <Button disabled={busy || !code.trim()} onClick={() => void act("code")}>{f.complete}</Button>
    </>}
    {active ? <Button disabled={busy} onClick={() => void act("cancel")}>{t.action.cancel}</Button>
      : <Button disabled={busy} onClick={() => void act("start")}>{f.start}</Button>}
  </section>;
}
