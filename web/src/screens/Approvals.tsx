import "./settings/settings.css";
import { ScreenHeader } from "../ui/primitives";
import { useDrawerButton } from "../app/Shell";
import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../api/client";
import type { components } from "../api/schema";
import { fill, useI18n } from "../i18n";
import { ApprovalCard as PromptCard } from "./work/ApprovalCard";

type Approval = components["schemas"]["Approval"];

const POLL_MS = 3000;
const TICK_MS = 1000;

function remaining(expiresAt: string, now: number): string | null {
  const seconds = Math.ceil((new Date(expiresAt).getTime() - now) / 1000);
  if (seconds <= 0) return null;
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

export function Approvals() {
  const { t } = useI18n();
  const a = t.approvals;
  const [approvals, setApprovals] = useState<Approval[] | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [failure, setFailure] = useState<string | null>(null);
  const [deciding, setDeciding] = useState(false);

  const load = useCallback(async () => {
    try {
      const pending = await api<Approval[]>("/approvals");
      // One that ran out of time stays on screen, so the person sees it was denied rather than vanish.
      setApprovals((current) => [
        ...(current ?? []).filter(
          (item) => new Date(item.expiresAt).getTime() <= Date.now() && !pending.some((next) => next.id === item.id),
        ),
        ...pending,
      ]);
      setFailure(null);
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    }
  }, [t]);

  useEffect(() => {
    void load();
    const poll = setInterval(() => void load(), POLL_MS);
    const tick = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => {
      clearInterval(poll);
      clearInterval(tick);
    };
  }, [load]);

  const decide = async (id: string, allow: boolean) => {
    setDeciding(true);
    setFailure(null);
    try {
      await api(`/approvals/${encodeURIComponent(id)}/decision`, { method: "POST", body: { allow } });
      setApprovals((current) => (current ?? []).filter((item) => item.id !== id));
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : t.error.unreachable);
    } finally {
      setDeciding(false);
    }
  };

  return (
    <><ScreenHeader menuButton={useDrawerButton()} title={a.title} /><div className="page approvals-page">
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {approvals?.length === 0 && <p className="meta">{a.empty}</p>}
      {approvals?.map((approval) => {
        const left = remaining(approval.expiresAt, now);
        return (
          <PromptCard
            key={approval.id}
            title={fill(a.asks, {
              client: approval.clientName,
              operation: approval.operation,
              target: approval.target === "pc" ? t.pc : approval.target === "pi" ? t.pi : a.hub,
            })}
            parameters={approval.params}
            note={
              <p className="mono" data-testid="approval-remaining">
                {left ? fill(a.remaining, { time: left }) : a.expired}
              </p>
            }
            choices={left ? [{ id: "deny", name: a.deny }, { id: "allow", name: a.allow, kind: "allow_once" }] : []}
            disabled={deciding}
            onChoose={(choice) => void decide(approval.id, choice === "allow")}
          />
        );
      })}
    </div></>
  );
}
