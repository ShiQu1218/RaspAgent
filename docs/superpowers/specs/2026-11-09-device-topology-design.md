# Device topology editor

Status: approved direction, 2026-11-09. Goal: an owner who manages several computers sees and edits, on one screen, which AI assistant runs on which computer, which local model it uses, and which computers it may operate, with permissions per link. The screen is for configuration only; tasks are still started from the existing work screen.

## Concepts

Three layers, kept separate:

| Layer | What it is | Where it can live |
|---|---|---|
| Local model (Engine) | Produces text only | A computer with a GPU, the Pi, or a cloud service |
| AI assistant (Agent) | The ACP loop that asks the model and calls tools | Any computer, or the Pi |
| Executor | Performs actions: screen, files, power, input | Every paired computer (the existing Windows service), exposed through the Hub's MCP tools |

Two kinds of link:

1. **Uses model**: AI assistant → local model.
2. **May operate**: AI assistant → computer, carrying a policy.

"Inference side" and "receiving side" are not stored roles. A computer hosting an assistant with outgoing *may operate* links is an inference side; a computer that such a link reaches is a receiving side. One computer can be both.

The Pi Hub remains the only router. Computers never connect to each other directly.

## Data model

Nodes are the existing records. No separate graph table holds them.

- **Computers:** the existing `computers` table. The Pi is a fixed node.
- **AI assistants:** `agents.Definition.Host` stays `"pc" | "pi"` (the runtime kind, used throughout the code). New field `ComputerID` (`computerId`) pins a `"pc"` assistant to one paired computer; it is required for `"pc"` and must be `0` for `"pi"`. New field `EngineID` (optional) stores the *uses model* link, which phase 2 stores and draws; making it the work screen's default model is a later change, and the model picker still chooses per task.
- **Local models:** `engines.Definition` gains the same `ComputerID` rule.
- **Scoping:** today `"pc"` means "the computer selected by `?computer=N`" and definitions are shared. After this change each computer's scope lists only Pi definitions and the definitions pinned to it, and starting a pinned definition from another computer's scope fails as not found. Creating a `"pc"` definition without `computerId` pins it to the scope's computer.
- **Control grants:** new table `control_grants(agent_id, computer_id, policy JSON, PRIMARY KEY(agent_id, computer_id))`. The policy is the existing five-class `ops.Policy` (`read`, `control`, `high_risk`, `engine_config`, `permission_admin` → `allow | approve | deny`). Cascade delete when the agent or computer is deleted.
- **No grant means deny** for every tool call that targets that computer.
- Grants target paired computers only. The Pi is a node that hosts assistants and models but cannot be the target of a grant in this project; Hub-level tools keep their current behaviour.
- **Layout:** new table `graph_layout(node_key, x, y)`. Positions only; deleting rows loses nothing but placement.

### Migration

- Every `"pc"` agent and engine gets `computerId: 1`. Owners who used a shared definition on computers 2 and later must copy or move it in the topology screen.
- Every existing Pi-hosted agent gets a grant to every paired computer with `ops.DefaultPolicy()`, matching its previous reach (it could operate any computer by being started from that computer's scope). Computer-hosted agents get no grants, matching their previous lack of MCP.
- Covered by a migration test in the style of `internal/hub/store/cli_migration_test.go`.

## Permission enforcement

- The MCP endpoint is already scoped per computer (`/mcp?computer=N`), and each token's client carries one policy. When a task starts, the Hub gives the assistant one MCP server per grant (`raspagent-computer-N`), each with its own temporary client whose policy is the grant's policy. The 17 existing tools do not change.
- A temporary client is **bound** to its computer (`ai_clients.computer_id`). Authentication refuses a bound token on any other computer's endpoint. External clients stay unbound, as today.
- Temporary clients are revoked when the task ends.
- Any assistant whose start command uses `@agentclientprotocol/claude-agent-acp` receives these servers, on the Pi or on a computer. Today only Pi-hosted Claude Code receives MCP.
- An assistant cannot create or widen its own grants, even with `permission_admin: allow`.
- External AI clients (token-based, `AIClients.tsx`) keep their current global policy and are not drawn on the graph in this project.

## API

All endpoints are in `api/openapi.yaml`; regenerate `schema.d.ts`. Owner only, enforced with the existing identity middleware; external AI clients and MCP tools are refused, with a test.

- `GET /topology` returns computers (with online state and GPU use), assistants, local models, grants, layout, and `finding`: the single most important warning computed by the Hub (for example, an assistant that may run high-risk operations on a computer without approval), or null.
- Moving an assistant or setting its model uses the existing agent update endpoint with `host` and `engineId`.
- Moving a local model uses the existing engine update endpoint with `host`.
- `PUT /grants/{assistantId}/{computerId}` with a policy body; `DELETE` on the same path.
- `PUT /topology/layout` saves a batch of positions.

## Errors

- Moving an assistant that has a live task returns `409`. UI copy: "This assistant is working. End its task first."
- Deleting a computer deletes its grants. Assistants and models on it are kept and shown in an "Unplaced" area.
- The backend rejects invalid links (assistant to assistant, model to computer, grant to an unknown computer). The UI blocks them too, but the backend is authoritative.
- Phase 1 and 2: a *uses model* link to a model on a different computer is rejected with a clear message ("Using a model on another computer is not supported yet").
- Every UI change is saved immediately. On failure the node or link returns to its previous place and a toast states the cause.

## Interface

Vocabulary follows the UI redesign spec: AI assistant / AI 助手, Local model / 本機模型, Computer / 電腦. The words Agent and Engine never appear. Link names: *Uses model* / 使用模型, *May operate* / 可以操作.

Style: the existing Graphite tokens (`web/src/ui/tokens.css`) with the *data terminal* app style from the design-taste-frontend skill: colour on data only (under 3% of pixels), every selection marked by a 1px `--accent-text` line, numbers in JetBrains Mono.

### Desktop (full editing), route `#/topology`

- Builder screen with no global navigation: a 44px top bar (back arrow, title, *Add computer*, *Auto layout*). Under it, the finding line when `finding` is not null.
- Left: a 232px palette with *AI assistant* and *Local model* to create, and existing unplaced items, each with a drag grip on a 40px pitch.
- Right: the canvas, a flat well on `--inset`, no dot grid. Built with `@xyflow/react`.
- **Computer frame:** header with name and `StatusDot`. A *May operate* socket on its right edge. GPU and VRAM figures are left out of phase 2.
- **Node card:** one shared width, 12px radius, 1px `--line` border, title 16/600, key-value rows on a 32px pitch with right-aligned mono values (VRAM, context length, state).
- Assistants and models sit inside their computer's frame. Dragging a card into another frame changes its `host`.
- **Links:** 1px orthogonal lines with 6px rounded elbows in `--muted`. Each *may operate* link has a label at its midpoint listing the policy in words ("Read · Control · High risk needs approval"). Only "High risk without approval" uses `--warn`. No colour coding by level.
- Selecting a node or link marks it with a 1px `--accent-text` line and opens the existing `PolicyEditor` in a right drawer.
- An empty frame shows a 1px dashed slot: "Drag an AI assistant here".
- Zoom and fit controls are pinned 16px inside the canvas's bottom-right corner.
- Invalid targets refuse the drop and show a not-allowed cursor.

### Phone (read-only list)

Grouped by computer. Each assistant lists *Uses model* (model and computer) and *May operate* rows (computer and policy summary). Tapping a *may operate* row opens `PolicyEditor` in a bottom sheet, the same component as desktop. Nothing is dragged on the phone.

### States

- Loading: frame skeletons.
- Computer offline: frame dimmed, grey `StatusDot`, links kept.
- One computer only: the Pi, that computer and its migrated grant, with one line: "Drag from an AI assistant to a computer to allow it."

## Phases

Each phase ships on its own.

| Phase | Scope | Estimate |
|---|---|---|
| 1 | Multi-computer `host`, `control_grants`, per-computer MCP enforcement, migration | 2-3 days |
| 2 | Topology screen: desktop editor and phone list | 3-4 days |
| 3 | Cross-computer model use (an assistant on B uses A's GPU) | 2-4 days, after a spike |

Phase 3 is separate because `modelproxy` listens only on the Hub's `127.0.0.1`. Routing B → Pi → A needs a new forwarding path whose latency is unmeasured. Phase 3 gets its own spec after the spike.

## Testing

- Go: migration (`computerId: 1` on `pc` definitions, grants for Pi-hosted agents); no MCP server without a grant; a bound token refused on another computer; each computer applies its own policy; `409` on moving a working assistant; owner-only access to the new endpoints.
- Vitest: link label wording; finding display.
- Playwright: desktop drag-to-connect and policy edit; phone list opening the policy sheet.

## Out of scope

- Workflow execution along links (ComfyUI-style "run").
- Live monitoring of which assistant is acting right now.
- External AI clients on the graph.
- Per-tool permissions.
