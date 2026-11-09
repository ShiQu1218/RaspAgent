import { useState } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { Alert, Button, ListGroup, ListRow, StatusDot } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { PolicyEditor } from "../settings/PolicyEditor";
import { peerCards } from "./graph";
import { computerLabel, findingText, grantPath, peerLink, peerMetrics, peerStatus, peerWakeable, policySummary, type GrantRef, type Peer, type Policy, type Topology } from "./model";
import type { TopologyState } from "./Topology";

type Schemas = components["schemas"];
type Assistant = Schemas["Agent"];
type Grant = Schemas["Grant"];

interface Frame {
  key: string;
  title: string;
  state?: string;
  assistants: Assistant[];
}

/** Only the risky phrase takes the warning colour, not the whole summary. */
export function warnPhrase(text: string, phrase: string) {
  const at = text.indexOf(phrase);
  if (at < 0) return text;
  return (
    <>
      {text.slice(0, at)}
      <span className="topology-risky">{phrase}</span>
      {text.slice(at + phrase.length)}
    </>
  );
}

function framesOf(data: Topology, t: ReturnType<typeof useI18n>["t"]): Frame[] {
  const known = new Set(data.computers.map((c) => c.id));
  const unplaced = data.assistants.filter((a) => a.host === "pc" && !known.has(a.computerId ?? 0));
  return [
    ...data.computers.map((c) => ({
      key: String(c.id),
      title: computerLabel(c, t.pc),
      state: c.state,
      assistants: data.assistants.filter((a) => a.host === "pc" && a.computerId === c.id),
    })),
    ...(unplaced.length ? [{ key: "unplaced", title: t.topology.unplaced, assistants: unplaced }] : []),
  ];
}

export function TopologyList({ data, peers, error, reload }: TopologyState) {
  const { t, lang } = useI18n();
  const s = t.topology;
  const [open, setOpen] = useState<GrantRef | null>(null);

  if (!data) {
    return error ? <Alert tone="danger">{error}</Alert> : <div aria-busy="true">{[0, 1].map((i) => <div key={i} className="topology-skeleton" />)}</div>;
  }

  const computerOf = (id: number) => data.computers.find((c) => c.id === id);
  const placeOf = (host: string, computerId?: number) => {
    const computer = computerOf(computerId ?? 0);
    if (!computer) return s.unplaced;
    return computer.id === 1 ? t.pc : <span className="mono">{computerLabel(computer, t.pc)}</span>;
  };
  const finding = data.finding ? findingText(data.finding, data, t) : "";
  const openPeer = open?.peer ? peers.find((p) => p.dnsName === open.peer) : undefined;
  const selected = open && (openPeer ? openPeer.remoteGrants?.find((g) => g.agentId === open.agentId) : data.grants.find((g) => g.agentId === open.agentId && g.computerId === open.computerId));
  const selectedAssistant = selected && data.assistants.find((a) => a.id === open.agentId);
  const selectedComputer = openPeer?.name ?? (open?.computerId !== undefined && computerOf(open.computerId) ? computerLabel(computerOf(open.computerId)!, t.thisComputer) : undefined);

  const modelRow = (a: Assistant) => {
    const model = data.models.find((m) => m.id === a.engineId);
    return (
      <ListRow
        testId={`uses-model-${a.id}`}
        label={s.usesModel}
        detail={model ? <>{model.name} · {placeOf(model.host, model.computerId)}</> : s.noModel}
      />
    );
  };

  const operateRow = (g: Grant) => {
    const computer = computerOf(g.computerId);
    if (!computer) return null;
    const summary = policySummary(g.policy, t);
    return (
      <ListRow
        key={g.computerId}
        testId={`may-operate-${g.agentId}-${g.computerId}`}
        label={s.mayOperate}
        detail={
          <span className="topology-lines">
            <span className={computer.id === 1 ? undefined : "mono"}>{computerLabel(computer, t.pc)}</span>
            <span>{summary.risky ? warnPhrase(summary.text, s.highRiskAllowed) : summary.text}</span>
          </span>
        }
        trailing={<Icon name="chevronRight" />}
        onClick={() => setOpen({ agentId: g.agentId, computerId: g.computerId })}
      />
    );
  };

  /** Another node that lets this assistant operate it; edited here, stored there. */
  const peerRow = (a: Assistant, p: Peer) => {
    const grant = p.remoteGrants?.find((g) => g.agentId === a.id);
    if (!grant) return null;
    const summary = policySummary(grant.policy, t);
    return (
      <ListRow
        key={p.dnsName}
        testId={`may-operate-${a.id}-peer-${p.dnsName}`}
        label={s.mayOperate}
        detail={
          <span className="topology-lines">
            <span>{p.name}</span>
            <span>{summary.risky ? warnPhrase(summary.text, s.highRiskAllowed) : summary.text}</span>
          </span>
        }
        trailing={<Icon name="chevronRight" />}
        onClick={() => setOpen({ agentId: a.id, peer: p.dnsName })}
      />
    );
  };

  return (
    <div className="topology-list">
      {error && <Alert tone="danger">{error}</Alert>}
      {finding && (
        <div data-testid="topology-finding">
          <Alert tone="warn">{finding}</Alert>
        </div>
      )}
      {framesOf(data, t).map((frame) => (
        <section
          key={frame.key}
          className="topology-frame"
          data-testid={`topology-frame-${frame.key}`}
          data-offline={frame.state !== undefined && frame.state !== "online-ready" ? "" : undefined}
        >
          <h2 className="section-title topology-frame-title">
            {frame.state !== undefined && <StatusDot tone={frame.state === "online-ready" ? "ok" : "neutral"} />}
            <span className={frame.key === "1" || frame.key === "unplaced" ? undefined : "mono"}>{frame.title}</span>
            {frame.state !== undefined && <span className="sr-only">{t.state[frame.state as keyof typeof t.state] ?? frame.state}</span>}
          </h2>
          {frame.assistants.length === 0 && <p className="meta topology-empty">{s.empty}</p>}
          {frame.assistants.map((a) => (
            <ListGroup key={a.id}>
              <ListRow testId={`assistant-${a.id}`} label={<strong>{a.name}</strong>} />
              {modelRow(a)}
              {data.grants.filter((g) => g.agentId === a.id).map(operateRow)}
              {peers.map((p) => peerRow(a, p))}
            </ListGroup>
          ))}
        </section>
      ))}
      {peers.map((p) => (
        <PeerSection key={p.dnsName} peer={p} t={t} lang={lang} wake={peerWakeable(p, data)} />
      ))}
      {selected && selectedAssistant && selectedComputer && (
        <Sheet
          title={fill(s.policyTitle, { assistant: selectedAssistant.name, computer: selectedComputer })}
          onClose={() => setOpen(null)}
        >
          <PolicyEditor
            subject={selectedAssistant.name}
            policy={selected.policy}
            save={(draft) =>
              api<{ policy: Policy }>(grantPath(open), { method: "PUT", body: { policy: draft }, computer: 1 }).then((grant) => grant.policy)
            }
            onSaved={() => void reload(!!open.peer)}
          />
          <Button block onClick={() => setOpen(null)}>
            {t.capture.close}
          </Button>
        </Sheet>
      )}
    </div>
  );
}

/** Another node's assistants, read-only: editing happens on that node's own site. */
function PeerSection({ peer, t, lang, wake }: { peer: Peer; t: ReturnType<typeof useI18n>["t"]; lang: string; wake: boolean }) {
  const s = t.topology;
  const status = peerStatus(peer, t, lang);
  const link = peerLink(peer);
  const assistants = peerCards(peer).flatMap((c) => (c.kind === "assistant" ? [c] : []));
  const labelOf = (id: number) => {
    const computer = peer.topology?.computers.find((c) => c.id === id);
    return computer ? computerLabel(computer, peer.name) : "";
  };
  return (
    <section className="topology-frame topology-peer" data-testid={`topology-peer-${peer.dnsName}`} data-greyed={peer.state === "online" ? undefined : ""}>
      <h2 className="section-title topology-frame-title">
        <StatusDot tone={peer.state === "online" ? "ok" : "neutral"} />
        <span>{peer.name}</span>
      </h2>
      <p className="meta topology-peer-line">
        {status && <span data-testid={`peer-state-${peer.dnsName}`}>{status}</span>}
        {link && (
          <a href={link} target="_blank" rel="noopener" data-testid={`peer-open-${peer.dnsName}`}>
            {fill(s.openOn, { name: peer.name })}
          </a>
        )}
      </p>
      {peer.metrics && <p className="meta" data-testid={`peer-metrics-${peer.dnsName}`}>{peerMetrics(peer.metrics, t)}</p>}
      {wake && <PeerWake peer={peer} />}
      {assistants.length === 0 && <p className="meta topology-empty">{s.empty}</p>}
      {assistants.map(({ assistant: a, model, grants }) => (
        <ListGroup key={a.id}>
          <ListRow label={<strong>{a.name}</strong>} />
          <ListRow label={s.usesModel} detail={model ? <>{model.name} · {labelOf(model.computerId ?? 0) || s.unplaced}</> : s.noModel} />
          {grants.map((g) => {
            const summary = policySummary(g.policy, t);
            return (
              <ListRow
                key={g.computerId}
                label={s.mayOperate}
                detail={
                  <span className="topology-lines">
                    <span>{labelOf(g.computerId)}</span>
                    <span>{summary.risky ? warnPhrase(summary.text, s.highRiskAllowed) : summary.text}</span>
                  </span>
                }
              />
            );
          })}
        </ListGroup>
      ))}
    </section>
  );
}

/** Sends Wake-on-LAN packets for a peer through this node, then says how it went. */
export function PeerWake({ peer }: { peer: Peer }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const wake = async () => {
    setBusy(true);
    setResult(null);
    try {
      await api(`/peers/${encodeURIComponent(peer.dnsName)}/wake`, { method: "POST", computer: 1 });
      setResult({ ok: true, text: t.topology.wakeSent });
    } catch (error) {
      setResult({ ok: false, text: error instanceof ApiError ? error.message : t.error.unreachable });
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="topology-peer-wake nodrag">
      <Button disabled={busy} onClick={() => void wake()} data-testid={`peer-wake-${peer.dnsName}`}>
        {t.topology.wake}
      </Button>
      {result && <Alert tone={result.ok ? "neutral" : "danger"}>{result.text}</Alert>}
    </div>
  );
}
