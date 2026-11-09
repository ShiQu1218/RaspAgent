import { BaseEdge, EdgeLabelRenderer, getSmoothStepPath, Position, type Edge, type EdgeProps } from "@xyflow/react";
import { createContext, useContext } from "react";
import { useI18n } from "../../i18n";
import { FRAME_PAD, GUTTER, type ModelLinkData, type OperateData } from "./graph";
import { policySummary } from "./model";
import { warnPhrase } from "./TopologyList";

export interface LinkRef {
  kind: "operate" | "uses";
  agentId: string;
  computerId?: number;
}

interface Actions {
  openLink: (link: LinkRef) => void;
  askRemove: (link: LinkRef) => void;
}

export const TopologyActions = createContext<Actions | null>(null);

export function useTopologyActions(): Actions {
  const actions = useContext(TopologyActions);
  if (!actions) throw new Error("useTopologyActions must be used inside TopologyActions");
  return actions;
}

const RADIUS = 6;
const LANE = 10;
/** Labels start just past the frame edge, on the link's first horizontal segment. */
const LABEL_INSET = FRAME_PAD + 8;

export function OperateLink({ id, sourceX, sourceY, targetX, targetY, data, selected }: EdgeProps<Edge<OperateData>>) {
  const { t } = useI18n();
  const { openLink, askRemove } = useTopologyActions();
  const { grant, side, lane } = data!;
  const viaRight = side === "right";
  // Each link climbs on its own vertical so labels to its left never sit on another line.
  const offset = GUTTER - 16 - lane * LANE;
  const centerX = targetX - 24 - lane * LANE;
  const [path] = getSmoothStepPath({
    sourceX,
    sourceY,
    sourcePosition: Position.Right,
    targetX,
    targetY,
    targetPosition: viaRight ? Position.Right : Position.Left,
    borderRadius: RADIUS,
    ...(viaRight ? { offset } : { centerX }),
  });
  const labelX = sourceX + LABEL_INSET;
  const maxWidth = (viaRight ? sourceX + FRAME_PAD + offset : centerX) - labelX - 12;
  const summary = policySummary(grant.policy, t);
  const link: LinkRef = { kind: "operate", agentId: grant.agentId, computerId: grant.computerId };
  return (
    <>
      <BaseEdge id={id} path={path} className="topology-link" />
      <EdgeLabelRenderer>
        <button
          type="button"
          className="topology-link-label nodrag nopan"
          data-selected={selected ? "" : undefined}
          data-testid={`operate-label-${grant.agentId}-${grant.computerId}`}
          style={{ transform: `translate(${labelX}px, ${sourceY}px) translateY(-50%)`, maxWidth }}
          onClick={() => openLink(link)}
          onKeyDown={(event) => {
            if (event.key !== "Delete" && event.key !== "Backspace") return;
            event.preventDefault();
            askRemove(link);
          }}
        >
          {summary.risky ? warnPhrase(summary.text, t.topology.highRiskAllowed) : summary.text}
        </button>
      </EdgeLabelRenderer>
    </>
  );
}

export function ModelLink({ id, sourceX, sourceY, targetX, targetY, targetPosition, data }: EdgeProps<Edge<ModelLinkData>>) {
  const same = targetPosition === Position.Left;
  const [path] = getSmoothStepPath({
    sourceX,
    sourceY,
    sourcePosition: Position.Left,
    targetX,
    targetY,
    targetPosition,
    borderRadius: RADIUS,
    // Stay inside the frame padding for a model in the same frame; hug the model's frame otherwise.
    ...(same ? { offset: FRAME_PAD - 4 } : { centerX: targetX + FRAME_PAD + 4 }),
  });
  return <BaseEdge id={id} path={path} className="topology-link" data-agent={data?.assistant.id} />;
}

export const edgeTypes = { operate: OperateLink, uses: ModelLink };
