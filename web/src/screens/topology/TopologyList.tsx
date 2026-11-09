import { useState } from "react";
import { api } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import { Alert, Button, ListGroup, ListRow, StatusDot } from "../../ui/primitives";
import { Sheet } from "../../ui/Sheet";
import { PolicyEditor } from "../settings/PolicyEditor";
import { computerLabel, findingText, policySummary, type Topology } from "./model";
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
    { key: "pi", title: t.pi, assistants: data.assistants.filter((a) => a.host === "pi") },
    ...data.computers.map((c) => ({
      key: String(c.id),
      title: computerLabel(c),
      state: c.state,
      assistants: data.assistants.filter((a) => a.host === "pc" && a.computerId === c.id),
    })),
    ...(unplaced.length ? [{ key: "unplaced", title: t.topology.unplaced, assistants: unplaced }] : []),
  ];
}

export function TopologyList({ data, error, reload }: TopologyState) {
  const { t } = useI18n();
  const s = t.topology;
  const [open, setOpen] = useState<{ agentId: string; computerId: number } | null>(null);

  if (!data) {
    return error ? <Alert tone="danger">{error}</Alert> : <div aria-busy="true">{[0, 1].map((i) => <div key={i} className="topology-skeleton" />)}</div>;
  }

  const computerOf = (id: number) => data.computers.find((c) => c.id === id);
  const placeOf = (host: string, computerId?: number) => {
    if (host === "pi") return t.pi;
    const computer = computerOf(computerId ?? 0);
    return computer ? <span className="mono">{computerLabel(computer)}</span> : s.unplaced;
  };
  const finding = data.finding ? findingText(data.finding, data, t) : "";
  const selected = open && data.grants.find((g) => g.agentId === open.agentId && g.computerId === open.computerId);
  const selectedAssistant = selected && data.assistants.find((a) => a.id === selected.agentId);
  const selectedComputer = selected && computerOf(selected.computerId);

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
            <span className="mono">{computerLabel(computer)}</span>
            <span>{summary.risky ? warnPhrase(summary.text, s.highRiskAllowed) : summary.text}</span>
          </span>
        }
        trailing={<Icon name="chevronRight" />}
        onClick={() => setOpen({ agentId: g.agentId, computerId: g.computerId })}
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
            <span className={frame.key === "pi" || frame.key === "unplaced" ? undefined : "mono"}>{frame.title}</span>
            {frame.state !== undefined && <span className="sr-only">{t.state[frame.state as keyof typeof t.state] ?? frame.state}</span>}
          </h2>
          {frame.assistants.length === 0 && <p className="meta topology-empty">{s.empty}</p>}
          {frame.assistants.map((a) => (
            <ListGroup key={a.id}>
              <ListRow testId={`assistant-${a.id}`} label={<strong>{a.name}</strong>} />
              {modelRow(a)}
              {data.grants.filter((g) => g.agentId === a.id).map(operateRow)}
            </ListGroup>
          ))}
        </section>
      ))}
      {data.computers.length === 0 && (
        <ListGroup>
          <ListRow label={s.pairFirst} href="#/settings/computer" trailing={<Icon name="chevronRight" />} />
        </ListGroup>
      )}
      {selected && selectedAssistant && selectedComputer && (
        <Sheet
          title={fill(s.policyTitle, { assistant: selectedAssistant.name, computer: computerLabel(selectedComputer) })}
          onClose={() => setOpen(null)}
        >
          <PolicyEditor
            subject={selectedAssistant.name}
            policy={selected.policy}
            save={(draft) =>
              api<Grant>(`/grants/${encodeURIComponent(selected.agentId)}/${selected.computerId}`, {
                method: "PUT",
                body: { policy: draft },
                computer: 1,
              }).then((grant) => grant.policy)
            }
            onSaved={() => void reload()}
          />
          <Button block onClick={() => setOpen(null)}>
            {t.capture.close}
          </Button>
        </Sheet>
      )}
    </div>
  );
}
