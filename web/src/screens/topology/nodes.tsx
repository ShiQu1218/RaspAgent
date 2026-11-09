import { Handle, Position, type NodeProps } from "@xyflow/react";
import { useI18n } from "../../i18n";
import { StatusDot } from "../../ui/primitives";
import { useTopologyActions } from "./edges";
import type { AssistantNode, FrameNode, ModelNode } from "./graph";
import { computerLabel } from "./model";

export function ComputerFrame({ data }: NodeProps<FrameNode>) {
  const { t } = useI18n();
  const computer = data.computerId;
  return (
    <div className="topology-frame-node" data-testid={`topology-frame-${computer ?? "pi"}`} data-offline={data.state !== undefined && data.state !== "online-ready" ? "" : undefined}>
      <div className="topology-frame-header">
        {data.state !== undefined && <StatusDot tone={data.state === "online-ready" ? "ok" : "neutral"} />}
        <span className={computer ? "mono" : undefined}>{data.title}</span>
        {data.state !== undefined && <span className="sr-only">{t.state[data.state as keyof typeof t.state] ?? data.state}</span>}
      </div>
      {data.empty && <div className="topology-slot">{t.topology.dropHere}</div>}
      {computer !== null && (
        <>
          <Handle type="target" position={Position.Left} id="left" className="topology-socket" title={t.topology.mayOperate} data-testid={`socket-${computer}`} />
          <Handle type="target" position={Position.Right} id="right" className="topology-socket" title={t.topology.mayOperate} data-testid={`socket-${computer}-right`} />
        </>
      )}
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
              <dd className="mono" title={computerLabel(computer)}>{computerLabel(computer)}</dd>
              <Handle type="source" position={Position.Right} id={`op-${g.computerId}`} className="topology-port topology-port-fixed" isConnectable={false} />
            </div>
          );
        })}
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

export const nodeTypes = { frame: ComputerFrame, assistant: AssistantCard, model: ModelCard };
