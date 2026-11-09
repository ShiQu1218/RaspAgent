# Device Topology Phase 2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A topology screen where the owner sees and edits which assistant and local model sit on which computer, which model each assistant uses, and which computers each assistant may operate.

**Architecture:** One backend read endpoint (`GET /api/v1/topology`) returns every computer, unscoped definitions, grants, saved positions and one finding. Edits reuse existing endpoints (agent/engine `PUT` with `computerId`, grants `PUT`/`DELETE`) plus `PUT /api/v1/topology/layout`. Desktop draws it with `@xyflow/react`; the phone shows a read-only list.

**Tech Stack:** Go 1.27, SQLite; React 19, TypeScript 5.9, Vite 8, `@xyflow/react` (new, pinned exact version), Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-09-device-topology-design.md` (Interface, API, Errors). Phase 1 is merged into this branch: `computerId`, `grants` package, `/api/v1/grants`.

## Global Constraints

- Code, comments, identifiers, commit messages in English. UI copy in both `web/src/i18n/en.ts` and `zh-TW.ts`.
- Vocabulary: AI assistant / AI 助手, Local model / 本機模型, Computer / 電腦, *Uses model* / 使用模型, *May operate* / 可以操作, Device topology / 裝置拓樸. Never show "Agent", "Engine", "grant", "host".
- Colours only from `web/src/ui/tokens.css`; no raw colours, gradients, shadows on resting surfaces, glows, emoji, dot grid. Coloured pixels under 3%: `--accent-text` only as a 1px selection line and focus ring, `--warn` only on the "High risk without approval" label and the finding line.
- Numbers and metadata in JetBrains Mono; text in Public Sans. Radius 12 for cards, 16 for frames and sheets. Touch targets ≥ 44px.
- Reuse `web/src/ui` primitives (`Button`, `IconButton`, `StatusDot`, `Sheet`, `ListGroup`, `ListRow`, `Alert`, `ScreenHeader`) and `Drawer` from `web/src/app`. No new one-off button or sheet styles.
- Computer label everywhere: `<hostname of agentUrl> / <mac>`, the same as `ComputerPicker`. No new computer name field.
- Phase 2 does not show GPU or VRAM figures (dropped from the spec's frame header; the per-computer metrics stream is not fetched for every computer).
- A *uses model* link to a model on a different computer is refused: backend 400 `model_on_other_computer`, UI copy "Using a model on another computer is not supported yet." Pi models are usable from any assistant.

## Review Focus

1. **Moving a card fails (409 busy, network):** the card returns to its previous frame and a toast shows the server message. Test in Task 3.
2. **An assistant whose model is deleted:** `engineId` pointing at a missing engine draws no link and saving the assistant is not blocked. Test in Task 1.
3. **Two browser tabs:** the screen refetches `/topology` after every successful edit, so a stale tab self-corrects on its next action. Test in Task 3 (refetch count).
4. **Zero computers paired:** the screen shows only the Pi frame and the line "Pair a computer first" with a link to `#/settings/computer`. Test in Task 2.
5. **Keyboard:** every node, link label and palette item is focusable; Enter on a link opens its policy; Delete on a selected link asks before removing the grant. Test in Task 3.

---

### Task 1: Topology read model and layout (backend)

**Files:**
- Create: `internal/hub/store/migrations/0014_graph_layout.sql` (`graph_layout(node_key TEXT PRIMARY KEY, x REAL NOT NULL, y REAL NOT NULL)`), wire in `store.go` as version 14 (fix the downgrade fixtures in `store_test.go`/`cli_migration_test.go` the same way phase 1 did)
- Modify: `internal/hub/agents/agents.go` (field `EngineID string \`json:"engineId,omitempty"\``)
- Create: `internal/hub/server/topology.go`, `internal/hub/server/topology_test.go`
- Modify: `internal/hub/server/computers.go` (register once in `registerComputers`, like grants), `internal/hub/server/agents.go` (engineId validation)
- Modify: `api/openapi.yaml`; regenerate `internal/api/api.gen.go` (`go generate ./internal/api`) and `web/src/api/schema.d.ts` (`npm --prefix web run gen`)

**Interfaces:**
- Produces `GET /api/v1/topology` → `200`:
  ```json
  {"computers":[{"id":1,"mac":"..","agentUrl":"..","state":"online-ready"}],
   "assistants":[<redacted Agent incl. computerId, engineId>],
   "models":[<Engine incl. computerId>],
   "grants":[<Grant>],
   "layout":{"computer:1":{"x":0,"y":0}},
   "finding":{"kind":"high-risk-without-approval","agentId":"..","computerId":2} | null}
  ```
  `state` is the computer's power manager `Status().State` (`ForComputer(id)` on the fleet; `"unknown"` when no power manager). Node keys: `pi`, `computer:<id>`, `assistant:<id>`, `model:<id>`. `finding` is the first grant ordered by `(agent_id, computer_id)` whose policy has `high-risk: allow`, else null.
- Produces `PUT /api/v1/topology/layout` body `{"positions":{"<nodeKey>":{"x":n,"y":n}}}` → `204`; upserts, at most 500 keys, keys must match `^(pi|computer:\d+|assistant:[A-Za-z0-9]+|model:[A-Za-z0-9]+)$`, finite numbers; else `400 invalid_layout`.
- Agent save rule: `engineId` empty, or an existing engine whose `host` is `pi` or whose `computerId` equals the agent's; another computer → `400 model_on_other_computer`; unknown engine → `400 invalid_agent`. Loading definitions never validates `engineId` (Review Focus 2).
- Both endpoints owner-only (global middleware) and refuse an `Authorization` header with `401 human_required`, like `grants.go`.

- [ ] **Step 1: Write failing tests** in `topology_test.go`: `TestTopologyListsEveryComputerAndDefinition` (two pairings, a pi agent, a `pc@2` agent with `engineId` of a `pc@2` engine, one grant: response contains both computers, both assistants unscoped, the engine, the grant, `finding` null); `TestTopologyFindingHighRiskWithoutApproval`; `TestLayoutRoundTripAndValidation` (bad key, NaN-free check via a string value, 501 keys → 400); `TestTopologyRefusesAITokens`; `TestAgentEngineOnOtherComputerRejected`; `TestAgentWithDeletedEngineStillSaves`.
- [ ] **Step 2: Run** `go test ./internal/hub/server -run 'Topology|Layout|AgentEngine|DeletedEngine'` → FAIL.
- [ ] **Step 3: Implement.** Read with unscoped `agents.Repository{DB}` and `engines.Repository{DB}`; redact assistants with `agents.Redacted`.
- [ ] **Step 4: Run** `go test ./...` and `npm --prefix web run build` → PASS.
- [ ] **Step 5: Commit** `feat: add topology read model and saved layout`

### Task 2: Shared pieces and the phone list (frontend)

**Files:**
- Modify: `web/src/screens/settings/PolicyEditor.tsx` → props `{ subject: string; policy: Policy; save: (draft: Policy) => Promise<Policy>; onSaved: (p: Policy) => void }`; `AIClients.tsx` passes its existing endpoint as `save`
- Create: `web/src/screens/topology/model.ts` (pure functions), `model.test.ts`
- Create: `web/src/screens/topology/Topology.tsx` (data loading, picks desktop or phone by `matchMedia("(min-width: 900px)")`), `TopologyList.tsx` (phone), `topology.css`
- Modify: `web/src/app/routes.ts` (`"topology"` route), the shell's route switch, `web/src/screens/settings/SettingsIndex.tsx` (first group, after models), both i18n files
- Test: `web/tests/e2e/topology.spec.ts` (phone part), `web/tests/e2e/topology-mock.ts`

**Interfaces:**
- Consumes: Task 1 response shape from `schema.d.ts`.
- Produces in `model.ts`:
  - `computerLabel(c: Computer): string`
  - `policySummary(p: Policy, t: Strings): { text: string; risky: boolean }` — classes allowed or needing approval, in order Read · Control · High risk · Model settings; "High risk without approval" when `high-risk` is `allow` (`risky: true`); "No access" when all are deny.
  - `findingText(f: Finding, topology: Topology, t: Strings): string` — e.g. "Claude Code can run high-risk actions on <label> without approval."
  - `useTopology(): { data: Topology | null; error: string | null; reload: () => Promise<void> }` in `Topology.tsx`.

- [ ] **Step 1: Write failing Vitest** `model.test.ts`: summary wording for allow/approve/deny mixes in en and zh-TW, the risky flag, "No access", `findingText` with names resolved and with a deleted assistant (falls back to nothing: returns empty string).
- [ ] **Step 2: Run** `npm --prefix web test` → FAIL. **Step 3: Implement** `model.ts`. **Step 4:** PASS.
- [ ] **Step 5: Write the failing phone e2e** at viewport 390×844: list grouped by computer frame headings (Pi first), each assistant shows *Uses model* and one *May operate* row per grant with its summary; tapping a row opens `Sheet` with `PolicyEditor`, saving sends `PUT /api/v1/grants/{agent}/{computer}` and the row text updates; finding line visible when present; zero computers shows "Pair a computer first" linking to `#/settings/computer` (Review Focus 4). No drag handles or canvas on the phone.
- [ ] **Step 6: Implement** route, settings entry, `Topology.tsx`, `TopologyList.tsx`, PolicyEditor refactor (keep AIClients e2e passing).
- [ ] **Step 7: Run** `npm --prefix web test`, `npm --prefix web run build`, `npx --prefix web playwright test topology settings` → PASS.
- [ ] **Step 8: Commit** `feat: add topology route and phone list`

### Task 3: Desktop editor (frontend)

**Files:**
- Modify: `web/package.json` (add `@xyflow/react` at an exact version released at least two weeks ago; import its base stylesheet only)
- Create: `web/src/screens/topology/TopologyCanvas.tsx`, `nodes.tsx` (ComputerFrame, AssistantCard, ModelCard), `edges.tsx` (ModelLink, OperateLink with midpoint label), `Palette.tsx`
- Modify: `Topology.tsx` (desktop branch), `topology.css`
- Test: `web/tests/e2e/topology.spec.ts` (desktop part)

**Interfaces:**
- Consumes: `model.ts`, `useTopology`, `PolicyEditor`, `Drawer`.
- Edits and the calls they make (each followed by `reload()`; on failure restore the previous position/link and show the error message in an `Alert` toast):
  - Drop an assistant/model card into another computer frame (or the Pi frame) → `PUT /api/v1/agents/{id}` or `/engines/{id}` with the full definition and the new `host`/`computerId`, sent to the card's **current** computer scope (`api(path, { computer })`).
  - Connect assistant → model → agent `PUT` with `engineId`. Connect assistant → a frame's *May operate* socket → `PUT /api/v1/grants/{agent}/{computer}` with `ops.DefaultPolicy()` minus permission-admin, then open its policy drawer.
  - Select a link → `Drawer` with `PolicyEditor` (operate links) or a "Remove link" button (model links). Delete key → confirm via `ConfirmAction`, then `DELETE` grant or agent `PUT` with empty `engineId`.
  - Node drag end → `PUT /api/v1/topology/layout` with that node's position, debounced 500ms.
  - Palette "AI assistant" / "Local model" → navigate to the existing create forms (`#/settings/assistants/new`, `#/settings/models/new`) with `?computer=<target>`; no new creation form.
- Layout (from the spec's Desktop section): 44px top bar, finding line, 232px palette, canvas on `--inset`, frames radius 16 with header (label, `StatusDot` from `state`), cards one width (280px) radius 12 with key-value rows on a 32px pitch, links 1px `--muted` orthogonal (`smoothstep`, `borderRadius: 6`), selection = 1px `--accent-text` outline, empty frame shows a 1px dashed slot "Drag an AI assistant here", zoom/fit controls 16px inside the bottom-right corner. Unsaved nodes without layout are placed by a simple column layout (Pi left, computers in id order).

- [ ] **Step 1: Write failing desktop e2e** at 1440×900 against `topology-mock.ts`: frames and cards render with mocked data; dragging a card to another frame sends the agent `PUT` with the new `computerId` to the old computer's scope; a mocked `409 assistant_busy` returns the card and shows "This assistant is working. End its task first." (Review Focus 1); connecting to a socket sends the grant `PUT` and opens the drawer; changing a policy updates the link label; `/topology` is fetched again after each edit (Review Focus 3); keyboard: Tab reaches a link label, Enter opens its drawer, Delete asks before removing (Review Focus 5); a model on another computer cannot be connected and shows the not-supported message.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `npm --prefix web test`, `npm --prefix web run build`, `npx --prefix web playwright test` → PASS.
- [ ] **Step 5: Visual check.** Add the topology screen at 1440 and 390 to `screenshots.spec.ts`, open both images, and fix anything that breaks the Global Constraints (colour budget, one card width, label overlap, focus ring visible).
- [ ] **Step 6: Commit** `feat: add desktop topology editor`
