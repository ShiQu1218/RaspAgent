import { Button } from "../../ui/primitives";
import { useState } from "react";
import { ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { fill, useI18n } from "../../i18n";

type Policy = components["schemas"]["AiPolicy"];
type Decision = components["schemas"]["PolicyDecision"];

const CLASSES = ["read", "control", "high-risk", "engine-config"] as const;
// These two let an AI run programs: directly, or by changing the commands the Hub runs.
const CAN_RUN_PROGRAMS: (typeof CLASSES)[number][] = ["high-risk", "engine-config"];

interface Props {
  /** Who gets these permissions, named in the risk warning. */
  subject: string;
  policy: Policy;
  save: (draft: Policy) => Promise<Policy>;
  onSaved: (policy: Policy) => void;
}

export function PolicyEditor({ subject, policy, save: send, onSaved }: Props) {
  const { t } = useI18n();
  const p = t.ai.policy;
  const [draft, setDraft] = useState<Policy>(policy);
  const [saved, setSaved] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const save = async () => {
    setSaved(false);
    setFailure(null);
    try {
      const next = await send(draft);
      onSaved(next);
      setSaved(true);
    } catch (error) {
      setFailure(error instanceof ApiError ? error.message : fill(t.error.failed, { code: "network" }));
    }
  };

  const risky = CAN_RUN_PROGRAMS.some((name) => draft[name] === "allow");
  return (
    <div className="settings-stack">
      {CLASSES.map((name) => (
        <label key={name} className="field">
          <span className="field-label">{p.classes[name]}</span>
          <select className="input"
            value={draft[name]}
            onChange={(e) => {
              setDraft({ ...draft, [name]: e.target.value as Decision });
              setSaved(false);
            }}
          >
            <option value="allow">{p.allow}</option>
            <option value="approve">{p.approve}</option>
            <option value="deny">{p.deny}</option>
          </select>
        </label>
      ))}
      <div className="field" data-testid="policy-permission-admin">
        <span className="field-label">{p.admin}</span>
        <strong>{p.never}</strong>
      </div>
      {risky && (
        <p className="alert" data-testid="risk-warning">
          {fill(p.warning, { client: subject })}
        </p>
      )}
      {failure && (
        <p role="alert" className="alert">
          {failure}
        </p>
      )}
      {saved && (
        <p className="meta" role="status">
          {p.saved}
        </p>
      )}
      <Button type="button" onClick={() => void save()}>
        {t.save}
      </Button>
    </div>
  );
}
