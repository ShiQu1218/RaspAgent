import { useI18n } from "../../i18n";
import { Icon } from "../../ui/Icon";
import type { Assistant, Model } from "./graph";

/** MIME type of a palette item dragged onto the canvas; the value is its node key. */
export const PALETTE_DRAG = "application/x-topology-node";

interface Props {
  /** The computer new items are created on. */
  target: number;
  unplaced: { assistants: Assistant[]; models: Model[] };
}

export function Palette({ target, unplaced }: Props) {
  const { t } = useI18n();
  const s = t.topology;
  const items = [
    ...unplaced.assistants.map((a) => ({ key: `assistant:${a.id}`, name: a.name, kind: s.assistant })),
    ...unplaced.models.map((m) => ({ key: `model:${m.id}`, name: m.name, kind: s.model })),
  ];
  return (
    <aside className="topology-palette" aria-label={t.settings.sections.topology}>
      <h2 className="topology-palette-title">{s.create}</h2>
      <a className="topology-palette-item" href={`?computer=${target}#/settings/assistants/new`}>
        <Icon name="plus" size={16} />
        <span>{s.assistant}</span>
      </a>
      <a className="topology-palette-item" href={`?computer=${target}#/settings/models/new`}>
        <Icon name="plus" size={16} />
        <span>{s.model}</span>
      </a>
      {items.length > 0 && (
        <>
          <h2 className="topology-palette-title">{s.unplaced}</h2>
          {items.map((item) => (
            <div
              key={item.key}
              className="topology-palette-item"
              draggable
              tabIndex={0}
              aria-label={`${item.kind}: ${item.name}`}
              onDragStart={(event) => {
                event.dataTransfer.setData(PALETTE_DRAG, item.key);
                event.dataTransfer.effectAllowed = "move";
              }}
            >
              <span>{item.name}</span>
              <span className="topology-card-kind">{item.kind}</span>
              <Icon name="grip" size={16} />
            </div>
          ))}
        </>
      )}
    </aside>
  );
}
