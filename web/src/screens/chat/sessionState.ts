export interface SessionEvent {
  seq: number;
  kind: string;
  data: unknown;
}
export interface StoredPrompt {
  text: string;
  afterSeq: number;
  attachments?: string[];
}
export interface PermissionOption {
  optionId: string;
  name: string;
  kind?: string;
}
export interface Permission {
  id: string;
  title: string;
  parameters?: unknown;
  options: PermissionOption[];
}
export interface Command {
  name: string;
  description?: string;
  input?: { hint?: string } | null;
}
export interface ConfigOption {
  id: string;
  name: string;
  category?: string;
  currentValue: string;
  options: { value: string; name: string }[];
}
export type Item =
  | { type: "user"; text: string; attachments?: string[] }
  | { type: "assistant"; text: string }
  | { type: "thought"; text: string }
  | { type: "tool"; id: string; title: string; status: string };

export interface SessionState {
  lastSeq: number;
  timeline: Item[];
  /** Prompts not yet placed, because no later event has arrived. */
  queued: StoredPrompt[];
  busy: boolean;
  exited: boolean;
  permissions: Permission[];
  commands: Command[];
  config: ConfigOption[];
  failure: string | null;
  output: string | null;
}

export type SessionAction =
  | { type: "event"; event: SessionEvent }
  | { type: "prompt"; prompt: StoredPrompt }
  | { type: "drop-prompt"; prompt: StoredPrompt }
  | { type: "answered"; id: string }
  | { type: "config-value"; optionId: string; value: string };

export function initialState(prompts: StoredPrompt[], busy: boolean): SessionState {
  return {
    lastSeq: 0,
    timeline: [],
    queued: prompts,
    busy,
    exited: false,
    permissions: [],
    commands: [],
    config: [],
    failure: null,
    output: null,
  };
}

const promptItem = (prompt: StoredPrompt): Item => ({ type: "user", text: prompt.text, attachments: prompt.attachments });

function appendChunk(timeline: Item[], type: "assistant" | "thought", text: string): Item[] {
  const last = timeline[timeline.length - 1];
  return last?.type === type
    ? [...timeline.slice(0, -1), { type, text: last.text + text }]
    : [...timeline, { type, text }];
}

function applyTool(timeline: Item[], data: { toolCallId?: string; title?: string; status?: string }): Item[] {
  const id = data.toolCallId ?? "";
  const index = timeline.findIndex((item) => item.type === "tool" && item.id === id);
  if (index < 0) return [...timeline, { type: "tool", id, title: data.title ?? id, status: data.status ?? "pending" }];
  return timeline.map((item, position) =>
    position === index && item.type === "tool"
      ? { ...item, title: data.title ?? item.title, status: data.status ?? item.status }
      : item,
  );
}

interface RawPermission {
  id: string | number;
  toolCall?: { title?: string; rawInput?: unknown };
  options?: PermissionOption[];
}

function toPermission(data: RawPermission): Permission {
  return {
    id: String(data.id),
    title: data.toolCall?.title ?? "",
    parameters: data.toolCall?.rawInput,
    options: data.options ?? [],
  };
}

interface RawEvent {
  content?: { text?: string };
  id?: string | number;
  availableCommands?: Command[];
  configOptions?: ConfigOption[];
  error?: string;
  stderr?: string;
}

function applyEvent(state: SessionState, event: SessionEvent): SessionState {
  // A prompt sent before this event belongs ahead of it, including after a reload.
  const placed = state.queued.filter((prompt) => prompt.afterSeq < event.seq);
  const base: SessionState = {
    ...state,
    lastSeq: event.seq,
    queued: state.queued.filter((prompt) => prompt.afterSeq >= event.seq),
    timeline: [...state.timeline, ...placed.map(promptItem)],
  };
  const data = (event.data ?? {}) as RawEvent;
  switch (event.kind) {
    case "text":
    case "thought": {
      const text = data.content?.text;
      const type = event.kind === "text" ? "assistant" : "thought";
      return { ...base, busy: true, timeline: text ? appendChunk(base.timeline, type, text) : base.timeline };
    }
    case "tool":
      return { ...base, busy: true, timeline: applyTool(base.timeline, event.data as never) };
    case "permission": {
      const permission = toPermission(event.data as RawPermission);
      return {
        ...base,
        busy: true,
        permissions: [...base.permissions.filter((item) => item.id !== permission.id), permission],
      };
    }
    case "permission_resolved":
      return { ...base, permissions: base.permissions.filter((item) => item.id !== String(data.id)) };
    case "commands":
      return { ...base, commands: data.availableCommands ?? [] };
    case "config":
      return { ...base, config: Array.isArray(event.data) ? (event.data as ConfigOption[]) : (data.configOptions ?? []) };
    case "done":
      return { ...base, busy: false };
    case "failed":
      return { ...base, busy: false, failure: data.error ?? "", output: data.stderr || base.output };
    case "exited":
      return { ...base, busy: false, exited: true, permissions: [], output: data.stderr || base.output };
    default:
      return base;
  }
}

export function reduceSession(state: SessionState, action: SessionAction): SessionState {
  switch (action.type) {
    case "event":
      return action.event.seq > state.lastSeq ? applyEvent(state, action.event) : state;
    case "prompt":
      return { ...state, queued: [...state.queued, action.prompt], failure: null };
    case "drop-prompt":
      return { ...state, queued: state.queued.filter((prompt) => prompt !== action.prompt) };
    case "answered":
      return { ...state, permissions: state.permissions.filter((item) => item.id !== action.id) };
    case "config-value":
      return {
        ...state,
        config: state.config.map((option) =>
          option.id === action.optionId ? { ...option, currentValue: action.value } : option,
        ),
      };
  }
}

/** Everything to show, with prompts no event has followed yet at the end. */
export function visibleItems(state: SessionState): Item[] {
  return [...state.timeline, ...state.queued.map(promptItem)];
}

/** A prompt no event has followed yet means work is still running, even right after a reload. */
export function isWorking(state: SessionState): boolean {
  return !state.exited && (state.busy || state.queued.length > 0);
}

/** `/effort` values come from the command's hint, such as "low | medium | high". */
export function effortValues(commands: Command[]): string[] {
  const hint = commands.find((command) => command.name === "effort")?.input?.hint ?? "";
  if (!hint.includes("|")) return [];
  return hint
    .split("|")
    .map((value) => value.replace(/[^\w-]/g, ""))
    .filter(Boolean);
}
