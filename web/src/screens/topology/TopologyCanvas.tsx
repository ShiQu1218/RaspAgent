import {
  ConnectionLineType,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useNodesState,
  useReactFlow,
  type Connection,
  type Edge,
  type FinalConnectionState,
} from "@xyflow/react";
import "@xyflow/react/dist/base.css";
import { useEffect, useId, useMemo, useRef, useState, type DragEvent, type ReactNode } from "react";
import { api, ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { ConfirmAction, ConfirmDialog } from "../../app/ConfirmAction";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, IconButton } from "../../ui/primitives";
import { clean } from "../settings/EngineForm";
import { PolicyEditor } from "../settings/PolicyEditor";
import { edgeTypes, TopologyActions, type LinkRef } from "./edges";
import { buildGraph, CARD_W, defaultPositions, FRAME_W, type Graph, type ModelLinkData, type OperateData, type TopologyNode, type XY } from "./graph";
import { agentBody, computerLabel, findingText, grantPath, modelUsable, peerEditable, type Place, type Policy } from "./model";
import { nodeTypes } from "./nodes";
import { Palette, PALETTE_DRAG } from "./Palette";
import type { TopologyState } from "./Topology";

type Engine = components["schemas"]["Engine"];

const LAYOUT_DEBOUNCE_MS = 500;
const TOAST_MS = 6000;
const FIT_PADDING = 0.06;
/** ops.DefaultPolicy() without permission-admin, which is always denied. */
const DEFAULT_POLICY: Policy = { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" };

const linkId = (link: LinkRef) =>
  link.kind === "uses" ? `uses:${link.agentId}` : `operate:${link.agentId}:${link.peer ? `peer:${link.peer}` : link.computerId}`;

function linkOf(edge: Edge): LinkRef {
  if (edge.type === "operate") return { kind: "operate", ...(edge.data as OperateData).link };
  return { kind: "uses", agentId: (edge.data as ModelLinkData).assistant.id };
}

function frameAt(graph: Graph, x: number, y: number) {
  return graph.frames.find((f) => x >= f.x && x <= f.x + FRAME_W && y >= f.y && y <= f.y + f.height);
}

export function TopologyCanvas(props: TopologyState) {
  return (
    <ReactFlowProvider>
      <Editor {...props} />
    </ReactFlowProvider>
  );
}

function Editor({ data, peers, error, reload }: TopologyState) {
  const { t } = useI18n();
  const s = t.topology;
  const flow = useReactFlow();
  const drawerTitle = useId();
  const [positions, setPositions] = useState<Record<string, XY>>({});
  const [toast, setToast] = useState<string | null>(null);
  const [open, setOpen] = useState<LinkRef | null>(null);
  const [removing, setRemoving] = useState<LinkRef | null>(null);
  // A drop on another frame changes where a command runs, so it waits for confirmation.
  const [moving, setMoving] = useState<{ key: string; frame: string } | null>(null);
  const pending = useRef<Record<string, XY>>({});
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const graph = useMemo(() => (data ? buildGraph(data, { ...data.layout, ...positions }, t.pc, peers) : null), [data, positions, t.pc, peers]);
  const [nodes, setNodes, onNodesChange] = useNodesState<TopologyNode>([]);

  useEffect(() => {
    if (graph) setNodes(graph.nodes);
  }, [graph, setNodes]);
  useEffect(() => {
    if (!toast) return;
    const id = setTimeout(() => setToast(null), TOAST_MS);
    return () => clearTimeout(id);
  }, [toast]);
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !document.querySelector("dialog[open]")) setOpen(null);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  const message = (failure: unknown) => (failure instanceof ApiError ? failure.message : fill(t.error.failed, { code: "network" }));

  const flush = () => {
    const changed = pending.current;
    pending.current = {};
    api("/topology/layout", { method: "PUT", body: { positions: changed }, computer: 1 }).then(() => reload(), (failure) => setToast(message(failure)));
  };
  const queueSave = (changed: Record<string, XY>) => {
    pending.current = { ...pending.current, ...changed };
    clearTimeout(timer.current);
    timer.current = setTimeout(flush, LAYOUT_DEBOUNCE_MS);
  };
  // A position dragged just before leaving the screen is still saved.
  const flushRef = useRef(flush);
  flushRef.current = flush;
  useEffect(
    () => () => {
      clearTimeout(timer.current);
      if (Object.keys(pending.current).length) flushRef.current();
    },
    [],
  );

  if (!data || !graph) {
    return (
      <Builder t={t}>
        <div className="topology-body">
          <div className="topology-canvas" aria-busy={!error}>
            {error ? <div className="topology-overlay"><Alert tone="danger">{error}</Alert></div> : <div className="topology-skeleton-frame" />}
          </div>
        </div>
      </Builder>
    );
  }

  const known = (id?: number) => data.computers.some((c) => c.id === id);
  const scopeOf = (host: string, computerId?: number) => (host === "pc" && known(computerId) ? computerId! : 1);
  const assistantOf = (key: string) => data.assistants.find((a) => `assistant:${a.id}` === key);
  const modelOf = (key: string) => data.models.find((m) => `model:${m.id}` === key);

  /** Every edit refetches the topology; a failure puts the graph back and says why. */
  const run = async (work: () => Promise<unknown>, withPeers = false) => {
    try {
      await work();
      setToast(null);
      await reload(withPeers);
      return true;
    } catch (failure) {
      setNodes(graph.nodes);
      setToast(message(failure));
      return false;
    }
  };

  const moveCard = (key: string, frame: string) => {
    const place: Place = Number(frame.slice("computer:".length));
    const assistant = assistantOf(key);
    if (assistant) {
      const computer = scopeOf(assistant.host, assistant.computerId);
      return run(() => api(`/agents/${encodeURIComponent(assistant.id)}`, { method: "PUT", body: agentBody(assistant, { place }), computer }));
    }
    const model = modelOf(key)!;
    const computer = scopeOf(model.host, model.computerId);
    return run(async () => {
      const engine = (await api<Engine[]>("/engines", { computer })).find((e) => e.id === model.id);
      if (!engine) throw new ApiError("not_found", fill(t.error.failed, { code: "not_found" }));
      await api(`/engines/${encodeURIComponent(model.id)}`, { method: "PUT", body: { ...clean(engine), host: "pc", computerId: place, confirmed: true }, computer });
    });
  };

  const onNodeDragStop = (_: unknown, node: TopologyNode) => {
    // A peer frame's position is this node's own layout, saved under peer:<dnsName>.
    if (node.type === "frame" || node.type === "peer") {
      setPositions((current) => ({ ...current, [node.id]: node.position }));
      queueSave({ [node.id]: node.position });
      return;
    }
    const parent = graph.frames.find((f) => f.key === node.parentId)!;
    const target = frameAt(graph, parent.x + node.position.x + CARD_W / 2, parent.y + node.position.y + 20);
    if (!target || target.key === node.parentId) setNodes(graph.nodes);
    else setMoving({ key: node.id, frame: target.key });
  };

  const isValidConnection = (c: Edge | Connection) => {
    const a = assistantOf(c.source);
    if (!a) return false;
    if (c.sourceHandle === "operate") {
      const peer = peers.find((p) => `peer:${p.dnsName}` === c.target);
      if (peer) return peerEditable(peer) && !peer.remoteGrants?.some((g) => g.agentId === a.id);
      return c.target.startsWith("computer:") && !data.grants.some((g) => g.agentId === a.id && `computer:${g.computerId}` === c.target);
    }
    const m = modelOf(c.target);
    return c.sourceHandle === "model" && !!m && m.id !== a.engineId && modelUsable(a, m);
  };

  const onConnect = async (c: Connection) => {
    const a = assistantOf(c.source)!;
    const computer = scopeOf(a.host, a.computerId);
    if (c.sourceHandle === "operate") {
      const link: LinkRef = c.target.startsWith("peer:")
        ? { kind: "operate", agentId: a.id, peer: c.target.slice("peer:".length) }
        : { kind: "operate", agentId: a.id, computerId: Number(c.target.slice("computer:".length)) };
      const saved = await run(() => api(grantPath(link), { method: "PUT", body: { policy: DEFAULT_POLICY }, computer: 1 }), !!link.peer);
      if (saved) setOpen(link);
      return;
    }
    const engineId = modelOf(c.target)!.id;
    await run(() => api(`/agents/${encodeURIComponent(a.id)}`, { method: "PUT", body: agentBody(a, { engineId }), computer }));
  };

  const onConnectEnd = (_: unknown, state: FinalConnectionState) => {
    if (state.isValid || state.fromHandle?.id !== "model" || !state.fromNode || !state.toNode) return;
    const a = assistantOf(state.fromNode.id);
    const m = modelOf(state.toNode.id);
    if (a && m && !modelUsable(a, m)) setToast(s.modelElsewhere);
  };

  const remove = (link: LinkRef) => {
    const a = data.assistants.find((item) => item.id === link.agentId);
    if (!a) return;
    setOpen(null);
    void run(
      () =>
        link.kind === "operate"
          ? api(grantPath(link), { method: "DELETE", computer: 1 })
          : api(`/agents/${encodeURIComponent(a.id)}`, { method: "PUT", body: agentBody(a, { engineId: "" }), computer: scopeOf(a.host, a.computerId) }),
      !!link.peer,
    );
  };

  const onDrop = (event: DragEvent) => {
    const key = event.dataTransfer.getData(PALETTE_DRAG);
    if (!key) return;
    event.preventDefault();
    const point = flow.screenToFlowPosition({ x: event.clientX, y: event.clientY });
    const frame = frameAt(graph, point.x, point.y);
    if (frame) void moveCard(key, frame.key);
  };

  // Canvas content stays at most one size larger than the chrome: never zoom past 100%.
  const fit = async () => {
    await flow.fitBounds(graph.bounds, { padding: FIT_PADDING });
    if (flow.getZoom() > 1) await flow.zoomTo(1);
  };

  const autoLayout = () => {
    const next = defaultPositions(data, graph.heights, peers);
    setPositions(next);
    queueSave(next);
  };

  const describe = (link: LinkRef) => {
    const a = data.assistants.find((item) => item.id === link.agentId);
    if (!a) return null;
    if (link.kind === "operate" && link.peer) {
      const peer = peers.find((p) => p.dnsName === link.peer);
      const grant = peer?.remoteGrants?.find((g) => g.agentId === a.id);
      return peer && grant ? { a, grant, title: fill(s.policyTitle, { assistant: a.name, computer: peer.name }) } : null;
    }
    if (link.kind === "operate") {
      const grant = data.grants.find((g) => g.agentId === a.id && g.computerId === link.computerId);
      const computer = data.computers.find((c) => c.id === link.computerId);
      return grant && computer ? { a, grant, title: fill(s.policyTitle, { assistant: a.name, computer: computerLabel(computer, t.thisComputer) }) } : null;
    }
    const model = data.models.find((m) => m.id === a.engineId);
    return model ? { a, model, title: fill(s.usesTitle, { assistant: a.name, model: model.name }) } : null;
  };
  const drawer = open && describe(open);
  const confirming = removing && describe(removing);

  const selectedFrame = nodes.find((n) => n.selected && n.type === "frame");
  const target = (selectedFrame?.type === "frame" && selectedFrame.data.computerId) || open?.computerId || data.computers[0]?.id || 1;
  const unplaced = {
    assistants: data.assistants.filter((a) => a.host === "pc" && !known(a.computerId)),
    models: data.models.filter((m) => m.host === "pc" && !known(m.computerId)),
  };
  const finding = data.finding ? findingText(data.finding, data, t) : "";
  const edges = graph.edges.map((e) => ({ ...e, selected: !!open && e.id === linkId(open) }));

  return (
    <Builder t={t} onAutoLayout={autoLayout}>
      {finding && (
        <div className="topology-finding" data-testid="topology-finding">
          <Alert tone="warn">{finding}</Alert>
        </div>
      )}
      <div className="topology-body">
        <Palette target={target} unplaced={unplaced} />
        <div className="topology-canvas">
          <TopologyActions.Provider value={{ openLink: setOpen, askRemove: setRemoving }}>
            <ReactFlow<TopologyNode>
              nodes={nodes}
              edges={edges}
              nodeTypes={nodeTypes}
              edgeTypes={edgeTypes}
              onNodesChange={onNodesChange}
              onNodeDragStop={onNodeDragStop}
              onConnect={(c) => void onConnect(c)}
              onConnectEnd={onConnectEnd}
              isValidConnection={isValidConnection}
              onEdgeClick={(_, edge) => setOpen(linkOf(edge))}
              onDragOver={(event) => {
                if (!event.dataTransfer.types.includes(PALETTE_DRAG)) return;
                event.preventDefault();
                event.dataTransfer.dropEffect = "move";
              }}
              onDrop={onDrop}
              connectionLineType={ConnectionLineType.SmoothStep}
              deleteKeyCode={null}
              onInit={() => void fit()}
              minZoom={0.3}
              maxZoom={2}
              colorMode="dark"
              // MIT licensed; the attribution is optional.
              proOptions={{ hideAttribution: true }}
            >
              <Panel position="bottom-right" className="topology-zoom">
                <IconButton icon="plus" label={s.zoomIn} onClick={() => void flow.zoomIn()} />
                <IconButton icon="minus" label={s.zoomOut} onClick={() => void flow.zoomOut()} />
                <IconButton icon="fit" label={s.fit} onClick={() => void fit()} />
              </Panel>
            </ReactFlow>
          </TopologyActions.Provider>
          {(data.computers.length === 1 || toast) && (
            <div className="topology-overlay">
              {toast ? <Alert tone="danger">{toast}</Alert> : <p className="meta">{s.oneComputer}</p>}
            </div>
          )}
        </div>
        {drawer && open && (
          <aside className="topology-drawer" aria-labelledby={drawerTitle}>
            <div className="topology-drawer-head">
              <h2 id={drawerTitle} className="topology-drawer-title">
                {drawer.title}
              </h2>
              <IconButton icon="close" label={s.close} onClick={() => setOpen(null)} />
            </div>
            {"grant" in drawer && drawer.grant ? (
              <PolicyEditor
                key={linkId(open)}
                subject={drawer.a.name}
                policy={drawer.grant.policy}
                save={(draft) => api<{ policy: Policy }>(grantPath(open), { method: "PUT", body: { policy: draft }, computer: 1 }).then((grant) => grant.policy)}
                onSaved={() => void reload(!!open.peer)}
              />
            ) : (
              <p className="meta">{fill(s.usesBody, { assistant: drawer.a.name, model: "model" in drawer && drawer.model ? drawer.model.name : "" })}</p>
            )}
            <ConfirmAction label={s.removeLink} title={s.removeLink} body={fill(s.removeLinkBody, { link: drawer.title })} onConfirm={() => remove(open)} />
          </aside>
        )}
      </div>
      {moving && (() => {
        const name = (assistantOf(moving.key) ?? modelOf(moving.key))?.name ?? "";
        const computer = data.computers.find((c) => `computer:${c.id}` === moving.frame);
        const target = computer ? computerLabel(computer, t.thisComputer) : "";
        const cancel = () => { setMoving(null); setNodes(graph.nodes); };
        return (
          <ConfirmDialog title={fill(s.moveTitle, { name, target })} confirmLabel={s.move} onCancel={cancel} onConfirm={() => { setMoving(null); void moveCard(moving.key, moving.frame); }}>
            <p>{fill(s.moveBody, { target })}</p>
          </ConfirmDialog>
        );
      })()}
      {removing && confirming && (
        <ConfirmDialog title={s.removeLink} confirmLabel={s.removeLink} danger onCancel={() => setRemoving(null)} onConfirm={() => { setRemoving(null); remove(removing); }}>
          <p>{fill(s.removeLinkBody, { link: confirming.title })}</p>
        </ConfirmDialog>
      )}
    </Builder>
  );
}

function Builder({ t, onAutoLayout, children }: { t: ReturnType<typeof useI18n>["t"]; onAutoLayout?: () => void; children: ReactNode }) {
  return (
    <div className="topology-builder">
      <header className="topology-bar">
        <IconButton icon="back" label={t.engines.form.back} onClick={() => { location.hash = "#/settings"; }} />
        <h1 className="topology-bar-title">{t.settings.sections.topology}</h1>
        <div className="topology-bar-actions">
          <Button variant="ghost" disabled={!onAutoLayout} onClick={onAutoLayout}>
            {t.topology.autoLayout}
          </Button>
        </div>
      </header>
      {children}
    </div>
  );
}
