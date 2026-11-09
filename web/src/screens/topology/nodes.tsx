import { Handle, Position, type NodeProps } from "@xyflow/react";
import { fill, useI18n } from "../../i18n";
import { StatusDot } from "../../ui/primitives";
import { useTopologyActions } from "./edges";
import { cardHeight, peerCardRows, type AssistantNode, type FrameNode, type ModelNode, type PeerNode } from "./graph";
import { computerLabel, peerEditable, peerLink, peerMetrics, peerStatus, policySummary } from "./model";
import { PeerWake, warnPhrase } from "./TopologyList";

export function ComputerFrame({ data }: NodeProps<FrameNode>) {
  const { t } = useI18n();
  const computer = data.computerId;
  return (
    <div className="topology-frame-node" data-testid={`topology-frame-${computer}`} data-offline={data.state !== undefined && data.state !== "online-ready" ? "" : undefined}>
      <div className="topology-frame-header">
        {data.state !== undefined && <StatusDot tone={data.state === "online-ready" ? "ok" : "neutral"} />}
        <span className={computer === 1 ? undefined : "mono"}>{data.title}</span>
        {data.state !== undefined && <span className="sr-only">{t.state[data.state as keyof typeof t.state] ?? data.state}</span>}
      </div>
      {data.empty && <div className="topology-slot">{t.topology.dropHere}</div>}
      {data.incoming.length > 0 && (
        <ul className="topology-incoming">
          {data.incoming.map((g) => {
            const summary = policySummary(g.policy, t);
            return (
              <li key={`${g.peer}/${g.agentId}`} data-testid={`incoming-${g.peer}-${g.agentId}`}>
                <span>{fill(t.topology.incoming, { assistant: g.agentId, peer: g.peer.split(".")[0] })}</span>
                <span className="meta">{summary.risky ? warnPhrase(summary.text, t.topology.highRiskAllowed) : summary.text}</span>
              </li>
            );
          })}
        </ul>
      )}
      <Handle type="target" position={Position.Left} id="left" className="topology-socket" title={t.topology.mayOperate} data-testid={`socket-${computer}`} />
      <Handle type="target" position={Position.Right} id="right" className="topology-socket" title={t.topology.mayOperate} data-testid={`socket-${computer}-right`} />
    </div>
  );
}

function CardHead({ title, kind }: { title: string; kind: string }) {
  return (
    <div className="topology-card-head">
      <span className="topology-card-title">{title}</span>
      <span className="topology-card-kind">{kind}</span>
    </div>
  );
}

export function AssistantCard({ data }: NodeProps<AssistantNode>) {
  const { t } = useI18n();
  const s = t.topology;
  const { openLink } = useTopologyActions();
  const a = data.assistant;
  return (
    <div className="topology-card" data-testid={`card-assistant-${a.id}`} data-offline={data.offline ? "" : undefined}>
      <CardHead title={a.name} kind={s.assistant} />
      <Handle type="source" position={Position.Right} id="operate" className="topology-port" style={{ top: 26 }} title={s.mayOperate} data-testid={`connect-${a.id}`} />
      <dl className="topology-rows">
        <div className="topology-row">
          <dt>{s.usesModel}</dt>
          <dd>
            {data.model ? (
              <button type="button" className="topology-row-link nodrag" onClick={() => openLink({ kind: "uses", agentId: a.id })}>
                {data.model.name}
              </button>
            ) : (
              s.noModel
            )}
          </dd>
          <Handle type="source" position={Position.Left} id="model" className="topology-port" title={s.usesModel} data-testid={`model-handle-${a.id}`} />
        </div>
        {data.grants.map((g) => {
          const computer = data.computers.find((c) => c.id === g.computerId)!;
          return (
            <div className="topology-row" key={g.computerId}>
              <dt>{s.mayOperate}</dt>
              <dd className={computer.id === 1 ? undefined : "mono"} title={computerLabel(computer, t.pc)}>{computerLabel(computer, t.pc)}</dd>
              <Handle type="source" position={Position.Right} id={`op-${g.computerId}`} className="topology-port topology-port-fixed" isConnectable={false} />
            </div>
          );
        })}
        {data.remote.map((p) => (
          <div className="topology-row" key={p.dnsName}>
            <dt>{s.mayOperate}</dt>
            <dd title={p.name}>{p.name}</dd>
            <Handle type="source" position={Position.Right} id={`op-peer:${p.dnsName}`} className="topology-port topology-port-fixed" isConnectable={false} />
          </div>
        ))}
      </dl>
    </div>
  );
}

export function ModelCard({ data }: NodeProps<ModelNode>) {
  const { t } = useI18n();
  const s = t.topology;
  const m = data.model;
  return (
    <div className="topology-card" data-testid={`card-model-${m.id}`} data-offline={data.offline ? "" : undefined}>
      <CardHead title={m.name} kind={s.model} />
      <Handle type="target" position={Position.Left} id="in" className="topology-port" style={{ top: 26 }} data-testid={`model-target-${m.id}`} />
      <Handle type="target" position={Position.Right} id="in-right" className="topology-port topology-port-quiet" style={{ top: 26 }} />
      <dl className="topology-rows">
        <div className="topology-row">
          <dt>{s.usedBy}</dt>
          <dd className="mono">{data.usedBy}</dd>
        </div>
      </dl>
    </div>
  );
}

/** Another node's frame: its cards drawn inside, read-only, with a link to edit them there. */
export function PeerFrame({ data }: NodeProps<PeerNode>) {
  const { t, lang } = useI18n();
  const s = t.topology;
  const p = data.peer;
  const status = peerStatus(p, t, lang);
  const link = peerLink(p);
  const labelOf = (id: number) => {
    const computer = p.topology?.computers.find((c) => c.id === id);
    return computer ? computerLabel(computer, p.name) : "";
  };
  return (
    <div className="topology-frame-node topology-peer" role="group" aria-label={p.name} data-testid={`topology-peer-${p.dnsName}`} data-greyed={p.state === "online" ? undefined : ""}>
      <div className="topology-frame-header">
        <StatusDot tone={p.state === "online" ? "ok" : "neutral"} />
        <span>{p.name}</span>
      </div>
      <Handle
        type="target"
        position={Position.Right}
        id="right"
        className="topology-socket"
        isConnectable={peerEditable(p)}
        title={peerEditable(p) ? s.mayOperate : s.peerOff}
        aria-disabled={peerEditable(p) ? undefined : true}
        data-testid={`socket-peer-${p.dnsName}`}
      />
      <div className="topology-peer-meta">
        {status && <span data-testid={`peer-state-${p.dnsName}`}>{status}</span>}
        {p.metrics && <span data-testid={`peer-metrics-${p.dnsName}`}>{peerMetrics(p.metrics, t)}</span>}
        {link && (
          <a className="nodrag" href={link} target="_blank" rel="noopener" data-testid={`peer-open-${p.dnsName}`}>
            {fill(s.openOn, { name: p.name })}
          </a>
        )}
      </div>
      {data.wake && <PeerWake peer={p} />}
      {data.cards.length === 0 && <div className="topology-slot">{s.empty}</div>}
      {data.cards.length > 0 && (
        <div className="topology-peer-cards">
          {data.cards.map((c) =>
            c.kind === "assistant" ? (
              <div className="topology-card" key={`assistant:${c.assistant.id}`} style={{ height: cardHeight(peerCardRows(c)) }}>
                <CardHead title={c.assistant.name} kind={s.assistant} />
                <dl className="topology-rows">
                  <div className="topology-row">
                    <dt>{s.usesModel}</dt>
                    <dd>{c.model?.name ?? s.noModel}</dd>
                  </div>
                  {c.grants.map((g) => (
                    <div className="topology-row" key={g.computerId}>
                      <dt>{s.mayOperate}</dt>
                      <dd title={labelOf(g.computerId)}>{labelOf(g.computerId)}</dd>
                    </div>
                  ))}
                </dl>
              </div>
            ) : (
              <div className="topology-card" key={`model:${c.model.id}`} style={{ height: cardHeight(1) }}>
                <CardHead title={c.model.name} kind={s.model} />
                <dl className="topology-rows">
                  <div className="topology-row">
                    <dt>{s.usedBy}</dt>
                    <dd className="mono">{c.usedBy}</dd>
                  </div>
                </dl>
              </div>
            ),
          )}
        </div>
      )}
    </div>
  );
}

export const nodeTypes = { frame: ComputerFrame, assistant: AssistantCard, model: ModelCard, peer: PeerFrame };
